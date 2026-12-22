package coordinator

import (
	"commandcenter/internal/capability"
	"commandcenter/internal/command"
	"commandcenter/internal/device"
	"fmt"
	"slices"

	"errors"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

type Coordinator struct {
	mu                    sync.RWMutex
	commands              map[string]command.Command
	results               map[string]command.CommandResult
	devices               map[string]device.Device
	capabilityDefinitions map[string]capability.Capability
	deviceCapabilities    map[string][]string
}

func generateID() string {
	return uuid.NewString()
}

func NewCoordinator() *Coordinator {

	coordinator := Coordinator{

		commands:              make(map[string]command.Command),
		results:               make(map[string]command.CommandResult),
		devices:               make(map[string]device.Device),
		capabilityDefinitions: make(map[string]capability.Capability),
		deviceCapabilities:    make(map[string][]string),
	}
	return &coordinator

}

func (c *Coordinator) CreateCommand(parsed command.Command) (command.Command, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	id := generateID()
	initdCommand, err := command.NewCommand(id, parsed)
	if err != nil {
		return parsed, err
	}
	c.commands[initdCommand.ID] = initdCommand
	return initdCommand, nil
}

func (c *Coordinator) GetCommand(id string) (command.Command, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if cmd, exists := c.commands[id]; exists {
		return cmd, nil
	}
	return command.Command{}, errors.New("command does not exist")
}

func (c *Coordinator) TransitionCommand(id string, next command.CommandStatus) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	cmd, exists := c.commands[id]
	if !exists {
		return errors.New("command does not exist")
	}

	if err := cmd.TransitionTo(next); err != nil {
		return err
	}

	c.commands[id] = cmd
	return nil
}

func (c *Coordinator) GetResult(commandID string) (command.CommandResult, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if cmdResult, exists := c.results[commandID]; exists {
		return cmdResult, nil
	}
	return command.CommandResult{}, errors.New("command result does not exist")
}
func (c *Coordinator) CancelCommand(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	cmd, exists := c.commands[id]
	if !exists {
		return errors.New("command does not exist")
	}

	if cmd.Status != command.QUEUED {
		return errors.New("command is not queued")
	}

	if err := cmd.TransitionTo(command.CANCELLED); err != nil {
		return err
	}

	c.commands[id] = cmd
	return nil
}

func (c *Coordinator) ExpireCommand(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	cmd, exists := c.commands[id]
	if !exists {
		return errors.New("command does not exist")
	}
	if cmd.Status == command.EXPIRED {
		return nil
	}
	if cmd.Status != command.QUEUED {
		return errors.New("command is not queued")
	}
	if cmd.ExpiresAt.IsZero() {
		return nil
	}
	if !time.Now().Before(cmd.ExpiresAt) {
		err := cmd.TransitionTo(command.EXPIRED)
		if err != nil {
			return err
		}
		c.commands[id] = cmd
		return nil
	}
	return nil
}

func (c *Coordinator) SubmitResult(result command.CommandResult) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	cmd, exists := c.commands[result.CommandID]
	if !exists {
		return errors.New("command does not exist")
	}
	if cmdResult, resultCommandexists := c.results[result.CommandID]; resultCommandexists {
		if cmdResult == result {
			return nil
		} else {
			return errors.New("inconsistent results")
		}
	}

	if err := result.Validate(); err != nil {
		return err
	}
	if cmd.Status != command.RUNNING {
		return errors.New("command not in running state")
	}
	if cmd.TargetDevice != result.DeviceID {
		return errors.New("command target device and result device do not match")
	}
	var cmdstatus command.CommandStatus
	if strings.TrimSpace(result.Error) == "" {
		cmdstatus = command.SUCCEEDED
	} else {
		cmdstatus = command.FAILED
	}

	err := cmd.TransitionTo(cmdstatus)
	if err != nil {
		return err
	}
	c.commands[result.CommandID] = cmd

	c.results[result.CommandID] = result
	return nil
}

func (c *Coordinator) ListCommands() []command.Command {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.commands == nil {
		return []command.Command{}
	}
	cpCmd := []command.Command{}

	for _, cmd := range c.commands {
		cmd.Options = maps.Clone(cmd.Options)
		cpCmd = append(cpCmd, cmd)
	}
	return cpCmd
}

func (c *Coordinator) RegisterDevice(id, name, os string) (device.Device, error) {
	d, err := device.NewDevice(id, name, os)
	if err != nil {
		return device.Device{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, exists := c.devices[d.ID]; exists {
		return device.Device{}, errors.New("device already registered")
	}
	c.devices[d.ID] = d
	return d, nil

}

func (c *Coordinator) GetDevice(id string) (device.Device, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	d, exists := c.devices[id]
	if !exists {
		return device.Device{}, errors.New("device does not exist")
	}
	return d, nil
}

func (c *Coordinator) ListDevices() []device.Device {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.devices == nil {
		return []device.Device{}
	}
	cpd := make([]device.Device, 0, len(c.devices))

	for _, d := range c.devices {

		cpd = append(cpd, d)
	}
	return cpd

}

func (c *Coordinator) UpdateDeviceStatus(id string, status device.DeviceStatus) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	d, exists := c.devices[id]
	if !exists {
		return errors.New("device does not exist")
	}
	d.Status = status
	if err := d.Validate(); err != nil {
		return err
	}
	c.devices[id] = d
	return nil
}
func (c *Coordinator) UpdateDeviceHeartbeat(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	d, exists := c.devices[id]
	if !exists {
		return errors.New("device does not exist")
	}
	d.LastHeartbeat = time.Now()
	if err := d.Validate(); err != nil {
		return err
	}
	c.devices[id] = d
	return nil
}

func (c *Coordinator) RegisterCapability(cap capability.Capability) error {
	cbd, err := capability.NewCapability(cap.Name, cap.Description, cap.Parameters)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, exists := c.capabilityDefinitions[cbd.Name]; exists {
		return errors.New("capability already registered")
	}
	c.capabilityDefinitions[cbd.Name] = cbd
	return nil
}

func (c *Coordinator) AddDeviceCapability(deviceID, capabilityName string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, deviceExists := c.devices[deviceID]
	if !deviceExists {
		return errors.New("device does not exist")
	}
	_, capabilityExists := c.capabilityDefinitions[capabilityName]
	if !capabilityExists {
		return errors.New("capability does not exist")
	}
	deviceHasCapability := slices.Contains(c.deviceCapabilities[deviceID], capabilityName)
	if deviceHasCapability {
		return errors.New("device already has the capability")
	}
	c.deviceCapabilities[deviceID] = append(c.deviceCapabilities[deviceID], capabilityName)
	return nil
}

func (c *Coordinator) GetDeviceCapabilities(deviceID string) ([]capability.Capability, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, deviceExists := c.devices[deviceID]
	if !deviceExists {
		return []capability.Capability{}, errors.New("device does not exist")
	}
	deviceCapabilities := c.deviceCapabilities[deviceID]
	if deviceCapabilities == nil {
		return []capability.Capability{}, nil
	}
	listCapabilities := make([]capability.Capability, 0, len(deviceCapabilities))
	for _, capabilityName := range deviceCapabilities {
		cap := c.capabilityDefinitions[capabilityName]
		cap.Parameters = slices.Clone(cap.Parameters)

		listCapabilities = append(listCapabilities, cap)
	}
	return listCapabilities, nil
}

func (c *Coordinator) RemoveDeviceCapability(deviceID, capabilityName string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, deviceExists := c.devices[deviceID]
	if !deviceExists {
		return errors.New("device does not exist")
	}
	if _, exists := c.capabilityDefinitions[capabilityName]; !exists {
		return errors.New("capability does not exist")
	}
	index := slices.Index(c.deviceCapabilities[deviceID], capabilityName)

	if index == -1 {
		return errors.New("device does not have this capability")
	}

	c.deviceCapabilities[deviceID] = slices.Delete(c.deviceCapabilities[deviceID], index, index+1)
	return nil
}

func (c *Coordinator) UpdateDeviceCapabilities(deviceID string, capabilityNames []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	_, deviceExists := c.devices[deviceID]
	if !deviceExists {
		return errors.New("device does not exist")
	}
	for _, capabilityName := range capabilityNames {
		if _, exists := c.capabilityDefinitions[capabilityName]; !exists {
			return fmt.Errorf("capability is not registered: %s", capabilityName)
		}
	}
	if capability.HasDuplicates(capabilityNames) {
		return errors.New("duplicate capability names")
	}

	c.deviceCapabilities[deviceID] = slices.Clone(capabilityNames)
	return nil
}

func (c *Coordinator) DeviceSupportsCommand(deviceID string, cmd command.Command) (bool, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if cmd.TargetDevice != deviceID {
		return false, errors.New("device ID does not match command target")
	}
	_, deviceExists := c.devices[deviceID]
	if !deviceExists {
		return false, errors.New("device does not exist")
	}
	definition, definitionExists := command.GetCommandDefinition(cmd.Domain, cmd.Operation)
	if !definitionExists {
		return false, errors.New("definition does not exist")
	}
	if !definition.RequiresDevice {
		return false, errors.New("command does not require a device")
	}
	if deviceHasCapability := slices.Contains(c.deviceCapabilities[deviceID], definition.RequiredCapability); deviceHasCapability {
		return true, nil
	}
	return false, nil
}
