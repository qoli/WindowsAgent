// Package rulefs owns durable metadata and cooperative reader/writer locks
// shared by the installed Rule store and the one-shot installer.
package rulefs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/strictjson"
)

// ReadJSON opens the selected file once. An atomic replacement during the
// read cannot splice a new revision into the old one.
func ReadJSON(name string, limit int64, v any) error {
	f, err := openRead(name)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return errors.New("invalid Rule metadata file")
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return err
	}
	if int64(len(b)) != info.Size() {
		return errors.New("Rule metadata changed while reading")
	}
	return DecodeJSON(b, v)
}

// DecodeJSON parses the exact buffer already checked against the reviewed digest.
func DecodeJSON(b []byte, v any) error {
	if err := strictjson.Validate(b); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func WriteJSON(name string, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	dir := filepath.Dir(name)
	if err = ruleinventory.Directory(dir); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return err
	}
	temp := f.Name()
	defer os.Remove(temp)
	_, err = f.Write(b)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return replace(temp, name)
}

func EnsureDir(root string, parts ...string) (string, error) {
	if err := ruleinventory.Directory(root); err != nil {
		return "", err
	}
	for _, s := range parts {
		if ruleinventory.ValidatePath(s) != nil || filepath.Base(s) != s {
			return "", fmt.Errorf("invalid path component %q", s)
		}
		root = filepath.Join(root, s)
		if err := os.Mkdir(root, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
		if err := ruleinventory.Directory(root); err != nil {
			return "", err
		}
	}
	return root, nil
}

var ErrBusy = errors.New("Rule transaction lock busy")

// Lock is held until the file closes, including process termination.
func Lock(dir, name string, exclusive, wait bool) (*os.File, error) {
	if err := ruleinventory.Directory(dir); err != nil {
		return nil, err
	}
	if ruleinventory.ValidatePath(name) != nil || filepath.Base(name) != name {
		return nil, errors.New("invalid lock name")
	}
	path := filepath.Join(dir, name)
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return nil, errors.New("invalid lock file")
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	if err = lock(f, exclusive, wait); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
