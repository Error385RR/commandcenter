package device

import (
	"errors"
	"strings"
	"time"
)

type DeviceStatus string

const (
	ONLINE     DeviceStatus = "ONLINE"
	OFFLINE    DeviceStatus = "OFFLINE"
	CONNECTING DeviceStatus = "CONNECTING"
)

type Device struct {
	ID            string
	Name          string
	OS            string
	Status        DeviceStatus
	LastHeartbeat time.Time
}

func NewDevice(id, name, os string) (Device, error) {
	device := Device{
		ID:     id,
		Name:   name,
		OS:     os,
		Status: OFFLINE,
	}
	if err := device.Validate(); err != nil {
		return Device{}, err
	}
	return device, nil
}

func (device *Device) Validate() error {
	if strings.TrimSpace(device.ID) == "" {
		return errors.New("empty device id")
	}
	if strings.TrimSpace(device.Name) == "" {
		return errors.New("empty device name")
	}
	if strings.TrimSpace(device.OS) == "" {
		return errors.New("empty OS field")
	}
	switch device.Status {
	case ONLINE, OFFLINE, CONNECTING:
		break
	default:
		return errors.New("invalid device status")
	}

	return nil
}
