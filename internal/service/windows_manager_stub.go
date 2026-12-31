//go:build !windows

package service

import (
	"context"
	"errors"
)

func windowsManager() (Manager, error) {
	return nil, errors.New("Windows service manager is only available on Windows")
}

func IsWindowsService() bool { return false }

func CheckWindowsServiceManagerAccess() error {
	return errors.New("Windows service manager is only available on Windows")
}

func PrepareWindowsState(string) error {
	return errors.New("Windows service state setup is only available on Windows")
}

func RunWindowsService(string, func(context.Context) error) error {
	return errors.New("Windows service hosting is only available on Windows")
}
