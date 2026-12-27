//go:build windows

package ruleapp

import (
	"crypto/sha256"
	"debug/pe"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Pin the app directory against rename and each approved executable against
// modification or replacement, including helpers loaded after startup.
func pin(path string, directory bool) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, launchError("asset_path")
	}
	access, share, flags := uint32(windows.GENERIC_READ), uint32(windows.FILE_SHARE_READ), uint32(windows.FILE_FLAG_OPEN_REPARSE_POINT)
	if directory {
		access = windows.FILE_READ_ATTRIBUTES
		share |= windows.FILE_SHARE_WRITE
		flags |= windows.FILE_FLAG_BACKUP_SEMANTICS
	}
	h, err := windows.CreateFile(p, access, share, nil, windows.OPEN_EXISTING, flags, 0)
	if err != nil {
		return nil, launchError("asset_open")
	}
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &info) != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 ||
		(info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != directory || (!directory && info.NumberOfLinks != 1) {
		windows.CloseHandle(h)
		return nil, launchError("asset_identity")
	}
	final := make([]uint16, 32768)
	n, err := windows.GetFinalPathNameByHandle(h, &final[0], uint32(len(final)), 0)
	if err != nil || n == 0 || n >= uint32(len(final)) || !strings.EqualFold(windows.UTF16ToString(final[:n]), "\\\\?\\"+path) {
		windows.CloseHandle(h)
		return nil, launchError("asset_location")
	}
	return os.NewFile(uintptr(h), path), nil
}

func verify(f *os.File, a asset) error {
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > 256<<20 {
		return launchError("asset_size")
	}
	hash := sha256.New()
	if n, e := io.Copy(hash, f); e != nil || n != st.Size() || hex.EncodeToString(hash.Sum(nil)) != a.SHA256 {
		return launchError("asset_digest")
	}
	// Inspect the reviewed bytes only. Console and DLL images are ineligible.
	image, err := pe.NewFile(f)
	if err != nil {
		return launchError("asset_pe")
	}
	defer image.Close()
	opt, ok := image.OptionalHeader.(*pe.OptionalHeader64)
	if !ok || image.Machine != pe.IMAGE_FILE_MACHINE_AMD64 || image.Characteristics&pe.IMAGE_FILE_DLL != 0 || opt.Subsystem != pe.IMAGE_SUBSYSTEM_WINDOWS_GUI {
		return launchError("asset_subsystem")
	}
	return nil
}

// A scheduled Capture Agent can run elevated. The helper always runs with
// the same user's non-elevated token or creation fails before any app code.
func createHelper(path string, args []string, job windows.Handle) (windows.ProcessInformation, error) {
	var pi windows.ProcessInformation
	app, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return pi, launchError("image_path")
	}
	cmd, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{path}, args...)))
	if err != nil {
		return pi, launchError("arguments")
	}
	dir, err := windows.UTF16PtrFromString(filepath.Dir(path))
	if err != nil {
		return pi, launchError("directory")
	}
	// PROC_THREAD_ATTRIBUTE_JOB_LIST attaches the private Job during creation,
	// eliminating a suspended orphan window if the Agent is killed mid-launch.
	const jobList = 0x0002000d
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return pi, launchError("job_attributes")
	}
	defer attrs.Delete()
	if attrs.Update(jobList, unsafe.Pointer(&job), unsafe.Sizeof(job)) != nil {
		return pi, launchError("job_list")
	}
	startup := windows.StartupInfoEx{StartupInfo: windows.StartupInfo{
		Cb: uint32(unsafe.Sizeof(windows.StartupInfoEx{})), Flags: windows.STARTF_USESHOWWINDOW, ShowWindow: windows.SW_HIDE,
	}, ProcThreadAttributeList: attrs.List()}
	flags := uint32(windows.CREATE_SUSPENDED | windows.CREATE_NO_WINDOW | windows.CREATE_UNICODE_ENVIRONMENT | windows.EXTENDED_STARTUPINFO_PRESENT)
	var own windows.Token
	if windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY|windows.TOKEN_DUPLICATE, &own) != nil {
		return pi, launchError("agent_token")
	}
	defer own.Close()
	t := own
	admin, err := tokenFlag(t, windows.TokenElevation)
	if err != nil {
		return pi, launchError("agent_elevation")
	}
	if admin {
		t, err = restrictedUser()
		if err != nil {
			return pi, err
		}
		defer t.Close()
	}
	if !standardUser(t) || !sameUser(t) {
		return pi, launchError("restricted_identity")
	}
	var env *uint16
	if windows.CreateEnvironmentBlock(&env, t, false) != nil {
		return pi, launchError("app_environment")
	}
	defer windows.DestroyEnvironmentBlock(env)
	if admin {
		err = windows.CreateProcessAsUser(t, app, cmd, nil, nil, false, flags, env, dir, &startup.StartupInfo, &pi)
	} else {
		err = windows.CreateProcess(app, cmd, nil, nil, false, flags, env, dir, &startup.StartupInfo, &pi)
	}
	if err != nil {
		return pi, fmt.Errorf("%w: %w", launchError("process_creation"), err)
	}
	return pi, nil
}

func (native) launch(b binding, valid func() bool) (process, error) {
	if err := noCollision(b, 0); err != nil {
		return nil, err
	}
	root := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(root) || len(filepath.VolumeName(root)) != 2 {
		return nil, launchError("local_app_data")
	}
	dir := filepath.Join(root, b.Directory)
	folder, err := pin(dir, true)
	if err != nil {
		return nil, err
	}
	files := []*os.File{folder}
	managed := false
	defer func() {
		if !managed {
			for _, f := range files {
				_ = f.Close()
			}
		}
	}()
	for _, a := range b.images() {
		f, err := pin(filepath.Join(dir, a.Name), false)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
		if err := verify(f, a); err != nil {
			return nil, err
		}
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, launchError("job_create")
	}
	defer func() {
		if !managed {
			windows.CloseHandle(job)
		}
	}()
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return nil, launchError("job_limits")
	}
	if !valid() {
		return nil, errStale
	}
	path := filepath.Join(dir, b.Image.Name)
	pi, err := createHelper(path, b.Args, job)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(pi.Thread)
	defer func() {
		if !managed {
			_ = windows.TerminateJobObject(job, 1)
			_, _ = windows.WaitForSingleObject(pi.Process, 1000)
			windows.CloseHandle(pi.Process)
		}
	}()
	id, err := processIdentity(pi.Process, pi.ProcessId, path, true)
	if err != nil {
		return nil, err
	}
	if err := noCollision(b, pi.ProcessId); err != nil {
		return nil, err
	}
	if !valid() {
		return nil, errStale
	}
	if prior, err := windows.ResumeThread(pi.Thread); err != nil || prior != 1 {
		return nil, launchError("child_resume")
	}
	managed = true
	return &handle{id: id, proc: pi.Process, job: job, files: files}, nil
}

// Restrict only the Agent's own primary token. Never open another user's
// process to acquire a token or request administrative launch rights.
func restrictedUser() (windows.Token, error) {
	adv := windows.NewLazySystemDLL("advapi32.dll")
	create := adv.NewProc("SaferCreateLevel")
	compute := adv.NewProc("SaferComputeTokenFromLevel")
	closeLevel := adv.NewProc("SaferCloseLevel")
	if create.Find() != nil || compute.Find() != nil || closeLevel.Find() != nil {
		return 0, launchError("restriction_api")
	}
	const machine = 1
	const normalUser = 0x20000
	const open = 1
	var level windows.Handle
	if ok, _, e := create.Call(machine, normalUser, open, uintptr(unsafe.Pointer(&level)), 0); ok == 0 {
		return 0, fmt.Errorf("%w: %w", launchError("restriction_level"), e)
	}
	defer closeLevel.Call(uintptr(level))
	var t windows.Token
	if ok, _, e := compute.Call(uintptr(level), 0, uintptr(unsafe.Pointer(&t)), 0, 0); ok == 0 || t == 0 {
		return 0, fmt.Errorf("%w: %w", launchError("restricted_token"), e)
	}
	sid, err := windows.CreateWellKnownSid(windows.WinMediumLabelSid)
	if err != nil {
		t.Close()
		return 0, launchError("medium_label")
	}
	levelInfo := windows.Tokenmandatorylabel{Label: windows.SIDAndAttributes{Sid: sid, Attributes: windows.SE_GROUP_INTEGRITY}}
	if e := windows.SetTokenInformation(t, windows.TokenIntegrityLevel, (*byte)(unsafe.Pointer(&levelInfo)), levelInfo.Size()); e != nil {
		t.Close()
		return 0, fmt.Errorf("%w: %w", launchError("lower_integrity"), e)
	}
	return t, nil
}
