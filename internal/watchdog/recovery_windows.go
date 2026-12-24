//go:build windows

package watchdog

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/whiteboxsolutions/go-ole"
	"github.com/whiteboxsolutions/go-ole/oleutil"
	"golang.org/x/sys/windows"
)

type WindowsTaskRecoverer struct{}

func (WindowsTaskRecoverer) RestartScheduledTask(ctx context.Context, recovery RecoveryRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err != nil {
		return fmt.Errorf("initialize Task Scheduler COM: %w", err)
	}
	defer ole.CoUninitialize()

	unknown, err := oleutil.CreateObject("Schedule.Service")
	if err != nil {
		return fmt.Errorf("create Task Scheduler service: %w", err)
	}
	defer unknown.Release()
	service, err := unknown.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return fmt.Errorf("query Task Scheduler service dispatch: %w", err)
	}
	defer service.Release()
	if err := callTaskSchedulerMethod(service, "Connect"); err != nil {
		return fmt.Errorf("connect to Task Scheduler service: %w", err)
	}

	folderVariant, err := oleutil.CallMethod(service, "GetFolder", `\`)
	if err != nil {
		return fmt.Errorf("open Task Scheduler root folder: %w", err)
	}
	defer folderVariant.Clear()
	folder := folderVariant.ToIDispatch()
	if folder == nil {
		return errors.New("Task Scheduler root folder did not return a dispatch object")
	}
	target := &comScheduledTask{folder: folder, name: recovery.ScheduledTaskName}
	defer func() {
		target.close()
		if target.previous != 0 {
			windows.CloseHandle(target.previous)
		}
	}()
	if err := target.reload(); err != nil {
		return err
	}
	return restartScheduledTask(ctx, recovery, target)
}

type comScheduledTask struct {
	folder   *ole.IDispatch
	name     string
	handle   *ole.VARIANT
	dispatch *ole.IDispatch
	session  uint32
	previous windows.Handle
}

func (t *comScheduledTask) close() {
	if t.handle != nil {
		t.handle.Clear()
		t.handle = nil
		t.dispatch = nil
	}
}

// GetTask can report HRESULT_FROM_WIN32(ERROR_FILE_NOT_FOUND) directly
// or in EXCEPINFO via IDispatch. Never infer absence from localized text,
// an access failure, or a transient Task Scheduler transport error.
func missingScheduledTask(err error) bool {
	const notFound = 0x80070002
	var failure *ole.OleError
	if !errors.As(err, &failure) {
		return false
	}
	if uint32(failure.Code()) == notFound {
		return true
	}
	const dispatchException = 0x80020009
	exception, ok := failure.SubError().(ole.EXCEPINFO)
	return uint32(failure.Code()) == dispatchException && ok && exception.SCODE() == notFound
}

func (t *comScheduledTask) reload() error {
	t.close()
	v, err := oleutil.CallMethod(t.folder, "GetTask", t.name)
	if err != nil {
		if missingScheduledTask(err) {
			return fmt.Errorf("%w: scheduled task %q is missing: %w", errTaskIdentity, t.name, err)
		}
		return fmt.Errorf("open scheduled task %q: %w", t.name, err)
	}
	t.handle = v
	t.dispatch = v.ToIDispatch()
	if t.dispatch == nil {
		return errors.New("task did not return a dispatch object")
	}
	return nil
}

func currentTaskUser(user string) (bool, error) {
	var sid *windows.SID
	var err error
	if strings.HasPrefix(strings.ToUpper(user), "S-1-") {
		sid, err = windows.StringToSid(user)
	} else {
		sid, _, _, err = windows.LookupSID("", user)
	}
	if err != nil {
		return false, err
	}
	current, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false, err
	}
	return sid.Equals(current.User.Sid), nil
}

func (t *comScheduledTask) Verify(ctx context.Context, r RecoveryRequest, stopping bool) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if executableKey(self) == executableKey(r.ExecutablePath) {
		return fmt.Errorf("%w: cannot recover watchdog", errTaskIdentity)
	}
	if !stopping && t.previous != 0 {
		if err := waitPreviousProcess(ctx, t.previous); err != nil {
			return err
		}
	}
	// Keep the observed process object alive while rechecking the PID.
	// A different process must never inherit our authority to stop it.
	if stopping && r.ObservedPID != 0 {
		t.previous, err = windows.OpenProcess(windows.SYNCHRONIZE, false, r.ObservedPID)
		if err != nil {
			return fmt.Errorf("track original process before stop: %w", err)
		}
	}
	inspector := WindowsProcessInspector{}
	session, err := inspector.SessionID()
	if err != nil {
		return fmt.Errorf("read watchdog session: %w", err)
	}
	current, err := inspector.FindByExecutablePath(ctx, r.ExecutablePath)
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	// Fetch a new registration for every mutation. Stop and Run can be
	// separated by seconds, during which the registered task can change.
	if err = t.reload(); err != nil {
		return err
	}
	v, err := oleutil.GetProperty(t.dispatch, "Xml")
	if err != nil {
		return fmt.Errorf("read registered task XML: %w", err)
	}
	defer v.Clear()
	if err = verifyTaskDefinition(v.ToString(), r, currentTaskUser); err != nil {
		return err
	}
	if err = verifyProcessBeforeMutation(r, stopping, session, current); err != nil {
		return err
	}
	state, err := t.State()
	if err != nil {
		return err
	}
	if (stopping && state != taskStateRunning) || (!stopping && state != taskStateReady) {
		return fmt.Errorf("scheduled task state changed before mutation (state %d)", state)
	}
	if r.RequireInteractiveSession {
		t.session = session
	}
	return ctx.Err()
}

// Task Scheduler may report READY before the original process actually
// exits. Wait for that exact handle, then recheck path, owner and absence.
func waitPreviousProcess(ctx context.Context, handle windows.Handle) error {
	deadline := time.Now().Add(15 * time.Second)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		result, err := windows.WaitForSingleObject(handle, 100)
		if err != nil {
			return fmt.Errorf("wait for original process: %w", err)
		}
		if result == windows.WAIT_OBJECT_0 {
			return nil
		}
		if result != uint32(windows.WAIT_TIMEOUT) || time.Now().After(deadline) {
			return fmt.Errorf("original process did not exit after scheduled task stop (wait %d)", result)
		}
	}
}

func (t *comScheduledTask) State() (uint32, error) {
	stateVariant, err := oleutil.GetProperty(t.dispatch, "State")
	if err != nil {
		return 0, fmt.Errorf("read task state: %w", err)
	}
	defer stateVariant.Clear()
	return uint32(stateVariant.Val), nil
}

func (t *comScheduledTask) Stop() error {
	return callTaskSchedulerMethod(t.dispatch, "Stop", 0)
}

func (t *comScheduledTask) Run() error {
	if t.session != 0 {
		const taskRunUseSessionID int32 = 4
		return callTaskSchedulerMethod(t.dispatch, "RunEx", nil, taskRunUseSessionID, int32(t.session), "")
	}
	return callTaskSchedulerMethod(t.dispatch, "Run", nil)
}

func callTaskSchedulerMethod(dispatch *ole.IDispatch, method string, arguments ...interface{}) error {
	result, err := oleutil.CallMethod(dispatch, method, arguments...)
	if result != nil {
		defer result.Clear()
	}
	return err
}
