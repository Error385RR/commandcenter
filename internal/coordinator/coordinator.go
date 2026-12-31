package coordinator

import (
	"commandcenter/internal/capability"
	"commandcenter/internal/command"
	"commandcenter/internal/device"
	"commandcenter/internal/protocol"
	"fmt"

	"slices"

	"errors"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// OfflinePolicy decides what happens to a command whose target is not online.
type OfflinePolicy string

const (
	RejectOffline OfflinePolicy = "reject"
	QueueOffline  OfflinePolicy = "queue"
	DefaultTTL                  = 5 * time.Minute
)

type Coordinator struct {
	// TTL and Offline must be set before the coordinator is shared.
	TTL     time.Duration
	Offline OfflinePolicy
	// RequireGrants refuses any command the owner has not granted.
	RequireGrants bool

	peers                   map[string]Peer
	manifests               map[string]map[string]capability.Manifest // by device, then name
	tokens                  map[string]time.Time
	enrollmentRequestsUntil time.Time

	store Store

	mu                    sync.RWMutex
	commands              map[string]command.Command
	results               map[string]command.CommandResult
	devices               map[string]device.Device
	capabilityDefinitions map[string]capability.Capability
	deviceCapabilities    map[string][]string
}

var ErrDeviceOffline = errors.New("device offline")

func generateID() string {
	return uuid.NewString()
}

func NewCoordinator() *Coordinator {

	coordinator := Coordinator{
		manifests: make(map[string]map[string]capability.Manifest),
		peers:     make(map[string]Peer),
		tokens:    make(map[string]time.Time),
		TTL:       DefaultTTL,
		Offline:   RejectOffline,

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
	initdCommand.Options = maps.Clone(initdCommand.Options)
	initdCommand.ExpiresAt = initdCommand.CreatedAt.Add(c.TTL)
	if err := c.putCommand(initdCommand); err != nil {
		return parsed, err
	}
	initdCommand.Options = maps.Clone(initdCommand.Options)
	return initdCommand, nil
}

func (c *Coordinator) GetCommand(id string) (command.Command, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if cmd, exists := c.commands[id]; exists {
		cmd.Options = maps.Clone(cmd.Options)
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

	return c.putCommand(cmd)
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

	return c.putCommand(cmd)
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
		return c.putCommand(cmd)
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
		if sameResult(cmdResult, result) {
			return nil
		} else {
			return errors.New("inconsistent results")
		}
	}

	if err := result.Validate(); err != nil {
		return err
	}
	switch cmd.Status {
	case command.ACCEPTED, command.RUNNING, command.RECOVERING, command.RECOVERY_REQUIRED:
	default:
		return errors.New("command cannot take a result in its current state")
	}
	if cmd.TargetDevice != result.DeviceID {
		return errors.New("command target device and result device do not match")
	}
	var cmdstatus command.CommandStatus
	if result.Unknown {
		cmdstatus = command.UNKNOWN
	} else if strings.TrimSpace(result.Error) == "" {
		cmdstatus = command.SUCCEEDED
	} else {
		cmdstatus = command.FAILED
	}

	err := cmd.TransitionTo(cmdstatus)
	if err != nil {
		return err
	}
	return c.putResult(cmd, result)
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
	if err := c.putDevice(d, nil); err != nil {
		return device.Device{}, err
	}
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
	return c.putDevice(c.devices[deviceID], append(slices.Clone(c.deviceCapabilities[deviceID]), capabilityName))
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
		if m, ok := c.manifests[deviceID][capabilityName]; ok {
			cap = capability.Capability{Name: m.Name, Description: m.Description}
			for _, o := range m.Options {
				cap.Parameters = append(cap.Parameters, o.Name)
			}
		}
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

	return c.putDevice(c.devices[deviceID], slices.Delete(slices.Clone(c.deviceCapabilities[deviceID]), index, index+1))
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

	return c.putDevice(c.devices[deviceID], slices.Clone(capabilityNames))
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

	definition, definitionExists := definitionOf(cmd)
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
func (c *Coordinator) ValidateCommandCapabilities(cmd command.Command) error {
	cmdDefinition, exists := definitionOf(cmd)
	if !exists {
		return errors.New("command definition does not exist")
	}
	if !cmdDefinition.RequiresDevice {
		return nil
	}
	deviceSupportsCommand, err := c.DeviceSupportsCommand(cmd.TargetDevice, cmd)
	if err != nil {
		return err
	}

	if !deviceSupportsCommand {
		return errors.New("device does not support command")
	}
	if cmd.External {
		if err := c.checkManifest(cmd); err != nil {
			return err
		}
	}
	if !c.permitted(cmd.TargetDevice, cmdDefinition.RequiredCapability) {
		return errors.New("permission not granted")
	}
	return nil
}

func (c *Coordinator) PrepareCommandDispatch(commandID string) error {
	// Phase 1: Retrieve the command.
	c.mu.RLock()
	cmd, exists := c.commands[commandID]
	c.mu.RUnlock()

	if !exists {
		return errors.New("command does not exist")
	}

	if cmd.Status != command.QUEUED {
		return errors.New("command not queued")
	}

	if !cmd.ExpiresAt.IsZero() && !time.Now().Before(cmd.ExpiresAt) {
		if err := c.ExpireCommand(commandID); err != nil {
			return err
		}
		return errors.New("command expired")
	}

	if err := c.ValidateCommandCapabilities(cmd); err != nil {
		return c.rejectCommand(commandID, err)
	}

	definition, exists := definitionOf(cmd)
	if !exists {
		return errors.New("command definition does not exist")
	}

	if definition.RequiresDevice {
		available, err := c.IsDeviceAvailable(cmd.TargetDevice)
		if err != nil {
			return err
		}

		if !available {
			if c.Offline == QueueOffline {
				return ErrDeviceOffline
			}
			return c.rejectCommand(commandID, ErrDeviceOffline)
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	cmdAfter, exists := c.commands[commandID]
	if !exists {
		return errors.New("command does not exist")
	}

	if cmdAfter.Status != command.QUEUED {
		return errors.New("command not queued")
	}

	if err := cmdAfter.TransitionTo(command.DISPATCHED); err != nil {
		return err
	}

	return c.putCommand(cmdAfter)
}
func (c *Coordinator) IsDeviceAvailable(deviceID string) (bool, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	d, exists := c.devices[deviceID]
	if !exists {
		return false, errors.New("device does not exist")
	}
	if !(d.Status == device.ONLINE) {
		return false, nil
	}
	return true, nil
}
func (c *Coordinator) rejectCommand(commandID string, cause error) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	cmd, exists := c.commands[commandID]
	if !exists {
		return errors.New("command does not exist")
	}

	if cmd.Status != command.QUEUED {
		return errors.New("command not queued")
	}

	if err := cmd.TransitionTo(command.REJECTED); err != nil {
		return err
	}

	cmd.RejectionReason = cause.Error()
	if err := c.putCommand(cmd); err != nil {
		return err
	}
	return cause
}
func (c *Coordinator) HandleCommandResponse(
	deviceID string,
	response protocol.CommandResponse,
) error {
	if err := response.Validate(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	cmd, exists := c.commands[response.CommandID]
	if !exists {
		return errors.New("command does not exist")
	}
	if deviceID != cmd.TargetDevice {
		return errors.New("device id does not match target device")
	}
	// Commands are redelivered until finished, so a repeated acceptance is normal.
	if response.Accepted {
		switch cmd.Status {
		case command.ACCEPTED, command.RUNNING, command.RECOVERING:
			return nil
		case command.RECOVERY_REQUIRED:
			if err := cmd.TransitionTo(command.RECOVERING); err != nil {
				return err
			}
			return c.putCommand(cmd)
		}
	}
	if cmd.Status != command.DISPATCHED {
		return errors.New("command not dispatched")
	}
	next := command.ACCEPTED
	if !response.Accepted {
		next = command.REJECTED
		cmd.RejectionReason = response.Error
	}
	if err := cmd.TransitionTo(next); err != nil {
		return err
	}
	return c.putCommand(cmd)
}

func (c *Coordinator) HandleCommandResult(deviceID string, result protocol.CommandResult) error {
	cmdResult := protocol.NewInternalCommandResult(deviceID, result)
	err := c.SubmitResult(cmdResult)
	if err != nil {
		return err
	}
	return nil
}
func (c *Coordinator) HandleCommandProgress(deviceID string, progress protocol.CommandProgress) error {
	if err := progress.Validate(); err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	cmd, exists := c.commands[progress.CommandID]
	if !exists {
		return errors.New("command does not exist")
	}
	if deviceID != cmd.TargetDevice {
		return errors.New("given device id does not match target device")
	}

	switch cmd.Status {
	case command.ACCEPTED:
		if err := cmd.TransitionTo(command.RUNNING); err != nil {
			return err
		}
	case command.RUNNING:
	default:
		return errors.New("command neither accepted or running")
	}
	cmd.Progress = progress.Progress
	cmd.ProgressMessage = progress.Message
	cmd.ProgressUpdatedAt = time.Now()
	return c.putCommand(cmd)
}
func (c *Coordinator) GetCommandProgress(
	commandID string,
) (protocol.CommandProgress, error) {
	cmd, err := c.GetCommand(commandID)
	if err != nil {
		return protocol.CommandProgress{}, err
	}
	if cmd.ProgressUpdatedAt.IsZero() {
		return protocol.CommandProgress{}, errors.New("no progress reported")
	}
	return protocol.CommandProgress{
		CommandID: cmd.ID,
		Progress:  cmd.Progress,
		Message:   cmd.ProgressMessage,
	}, nil

}
func (c *Coordinator) GetCommandStatus(
	commandID string,
) (command.CommandStatus, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	cmd, exists := c.commands[commandID]
	if !exists {
		return "", errors.New("command does not exist")
	}
	return cmd.Status, nil
}
func (c *Coordinator) ListActiveCommands() []command.Command {
	c.mu.RLock()
	defer c.mu.RUnlock()

	listOfActiveCommands := make([]command.Command, 0, len(c.commands))
	for _, cmd := range c.commands {
		switch cmd.Status {
		case command.ACCEPTED,
			command.QUEUED,
			command.DISPATCHED,
			command.RUNNING,
			command.RECOVERING,
			command.RECOVERY_REQUIRED:
			cmd.Options = maps.Clone(cmd.Options)
			listOfActiveCommands = append(listOfActiveCommands, cmd)
		default:
			continue

		}
	}
	return listOfActiveCommands
}

func sameResult(a, b command.CommandResult) bool {
	if !a.StartedAt.Equal(b.StartedAt) || !a.FinishedAt.Equal(b.FinishedAt) {
		return false
	}
	a.StartedAt, a.FinishedAt = b.StartedAt, b.FinishedAt
	return a == b
}

func definitionOf(cmd command.Command) (command.CommandDefinition, bool) {
	if cmd.External {
		return command.CommandDefinition{RequiresDevice: true, RequiredCapability: cmd.Domain + "." + cmd.Operation}, true
	}
	return command.GetCommandDefinition(cmd.Domain, cmd.Operation)
}

func (c *Coordinator) checkManifest(cmd command.Command) error {
	c.mu.RLock()
	m, ok := c.manifests[cmd.TargetDevice][cmd.Domain+"."+cmd.Operation]
	c.mu.RUnlock()
	if !ok {
		return errors.New("device does not support command")
	}
	if m.Risk != capability.Read {
		return errors.New("only read capabilities can run until confirmation exists")
	}
	return m.Check(cmd.Options)
}
