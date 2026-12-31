// Package tui provides the keyboard-driven front end for ccctl.
package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"commandcenter/internal/api"
	"commandcenter/internal/command"
	"commandcenter/internal/coordinator"
	"commandcenter/internal/device"
	"commandcenter/internal/local"
)

type action struct {
	label       string
	args        []string
	form        string
	interactive bool
}

type inputField struct {
	name, label, value string
	required, secret   bool
}

type inputForm struct {
	title, help string
	kind        string
	fields      []inputField
	cursor      int
}

var services = []string{"coordinator", "agent"}

type model struct {
	page                string
	owner               *ownerClient
	settingsPath        string
	gateway             gatewaySettings
	service             int
	cursor              int
	message             string
	busy                bool
	form                *inputForm
	result              string
	showResult          bool
	devices             []device.Device
	peers               []coordinator.Peer
	history             []command.Command
	caps                []coordinator.Declared
	selected            string
	commandText         string
	currentCommand      *command.Command
	currentReply        api.Reply
	confirmGrant        bool
	confirmApproval     bool
	confirmRejection    bool
	approvalID          string
	approvalKey         string
	approvalFingerprint string
	resultBack          string
}

type actionFinishedMsg struct{ err error }
type snapshotMsg struct {
	devices []device.Device
	peers   []coordinator.Peer
	history []command.Command
	err     error
}
type capabilitiesMsg struct {
	caps []coordinator.Declared
	err  error
}
type grantMsg struct{ err error }
type approvalMsg struct {
	id       string
	rejected bool
	err      error
}
type submitMsg struct {
	reply api.Reply
	err   error
}
type commandUpdateMsg struct {
	reply api.Reply
	err   error
}
type pollTickMsg struct{}
type commandOutputMsg struct {
	output string
	err    error
}

func Run(socketPath string) error {
	settingsPath, err := gatewaySettingsPath()
	if err != nil {
		return err
	}
	gateway, settingsErr := loadGatewaySettings(settingsPath)
	initial := model{page: "home", owner: newOwnerClient(socketPath), gateway: gateway, settingsPath: settingsPath}
	if settingsErr != nil {
		initial.message = "Could not load saved gateway settings: " + settingsErr.Error()
	}
	program := tea.NewProgram(initial)
	_, err = program.Run()
	return err
}

func (m model) Init() tea.Cmd {
	if m.owner == nil {
		return nil
	}
	return loadSnapshot(m.owner)
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch value := msg.(type) {
	case snapshotMsg:
		m.busy = false
		m.devices, m.peers, m.history = value.devices, value.peers, value.history
		if value.err != nil {
			m.message = "Coordinator data unavailable: " + value.err.Error()
		} else {
			m.message = ""
		}
		return m, nil
	case capabilitiesMsg:
		m.busy = false
		if value.err != nil {
			m.message = "Could not load capabilities: " + value.err.Error()
		} else {
			m.caps = value.caps
			m.page = "capabilities"
			m.cursor = 0
			m.message = ""
		}
		return m, nil
	case grantMsg:
		m.busy = false
		m.confirmGrant = false
		if value.err != nil {
			m.message = "Capability change failed: " + value.err.Error()
			return m, nil
		}
		m.message = "Capability grant updated."
		m.busy = true
		return m, loadCapabilities(m.owner, m.selected)
	case approvalMsg:
		m.busy = false
		m.confirmApproval = false
		m.confirmRejection = false
		m.approvalID, m.approvalKey = "", ""
		m.approvalFingerprint = ""
		if value.err != nil {
			action := "approval"
			if value.rejected {
				action = "rejection"
			}
			m.message = "Enrollment " + action + " failed: " + value.err.Error()
			return m, nil
		}
		for i := range m.peers {
			if m.peers[i].ID == value.id {
				if value.rejected {
					m.peers[i].State = coordinator.Revoked
				} else {
					m.peers[i].State = coordinator.Approved
				}
			}
		}
		if value.rejected {
			m.message = value.id + " enrollment was rejected."
		} else {
			m.message = value.id + " enrollment approved."
		}
		return m, nil
	case submitMsg:
		m.busy = false
		if value.err != nil {
			m.result = value.err.Error()
			m.page = "command-result"
			return m, nil
		}
		m.currentReply = value.reply
		m.currentCommand = value.reply.Command
		m.result = ""
		m.page = "command-result"
		if m.currentCommand != nil && !commandDone(m.currentCommand.Status) {
			return m, tea.Tick(600*time.Millisecond, func(time.Time) tea.Msg { return pollTickMsg{} })
		}
		return m, nil
	case commandUpdateMsg:
		m.busy = false
		if value.err != nil {
			m.message = "Command status refresh failed: " + value.err.Error()
			return m, nil
		}
		m.currentReply = value.reply
		m.currentCommand = value.reply.Command
		if m.currentCommand != nil && !commandDone(m.currentCommand.Status) {
			return m, tea.Tick(600*time.Millisecond, func(time.Time) tea.Msg { return pollTickMsg{} })
		}
		return m, nil
	case pollTickMsg:
		if m.currentCommand != nil && m.owner != nil && !commandDone(m.currentCommand.Status) {
			m.busy = true
			return m, pollCommand(m.owner, m.currentCommand.ID)
		}
		return m, nil
	}
	if output, ok := msg.(commandOutputMsg); ok {
		m.busy = false
		m.message = ""
		m.showResult = true
		m.result = strings.TrimSpace(output.output)
		if output.err != nil {
			if m.result != "" {
				m.result += "\n\n"
			}
			m.result += "Command error: " + output.err.Error()
		}
		if m.result == "" {
			m.result = "Command completed with no output."
		}
		return m, nil
	}
	if finished, ok := msg.(actionFinishedMsg); ok {
		m.busy = false
		if finished.err != nil {
			m.message = "Command finished with an error: " + finished.err.Error()
		} else {
			m.message = "Command finished."
		}
		return m, nil
	}
	if pasted, ok := msg.(tea.PasteMsg); ok {
		if m.busy {
			return m, nil
		}
		value := strings.TrimSpace(pasted.Content)
		if strings.ContainsAny(value, "\r\n") {
			m.message = "Paste one value at a time; line breaks are not accepted."
			return m, nil
		}
		if m.form != nil && m.form.cursor < len(m.form.fields) {
			m.form.fields[m.form.cursor].value += value
			m.message = ""
			return m, nil
		}
		if m.page == "command" {
			m.commandText += value
			m.message = ""
		}
		return m, nil
	}
	key, ok := msg.(tea.KeyPressMsg)
	if !ok || m.busy {
		return m, nil
	}
	if m.showResult {
		switch key.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "enter", "esc":
			m.showResult = false
			m.result = ""
			return m, nil
		default:
			return m, nil
		}
	}
	if m.form != nil {
		return m.updateForm(key)
	}
	if m.page == "home" || m.page == "agents" {
		return m.updateAgentList(key)
	}
	if m.page == "agent-detail" {
		return m.updateAgentDetail(key)
	}
	if m.page == "capabilities" {
		return m.updateCapabilities(key)
	}
	if m.page == "command" {
		return m.updateCommandForm(key)
	}
	if m.page == "command-result" {
		if key.String() == "q" || key.String() == "ctrl+c" {
			return m, tea.Quit
		}
		if key.String() == "esc" || key.String() == "enter" {
			m.page = m.resultBack
		}
		return m, nil
	}
	if m.page == "history" {
		return m.updateHistory(key)
	}
	if m.page == "pending" {
		return m.updatePending(key)
	}
	if m.page == "gateway" {
		return m.updateGatewayPage(key)
	}
	if m.page == "services" {
		return m.updateServicePage(key)
	}
	switch key.String() {
	case "ctrl+c", "q":
		return m, tea.Quit
	case "left", "h":
		if m.service > 0 {
			m.service--
			m.cursor = 0
		}
	case "right", "l":
		if m.service < len(services)-1 {
			m.service++
			m.cursor = 0
		}
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(actionsFor(services[m.service]))-1 {
			m.cursor++
		}
	case "enter":
		choices := actionsFor(services[m.service])
		if m.cursor >= len(choices) {
			return m, nil
		}
		choice := choices[m.cursor]
		if choice.form != "" {
			m.form = newForm(choice.form)
			m.message = ""
			return m, nil
		}
		m.busy = true
		m.message = "Running " + choice.label + "…"
		return m, runCommand(choice.args, choice.interactive)
	case "?":
		m.message = "Use arrows or hjkl to navigate, Enter to run, q to quit."
	}
	return m, nil
}

func loadSnapshot(owner *ownerClient) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		devices, deviceErr := owner.devices(ctx)
		peers, peerErr := owner.peers(ctx)
		history, historyErr := owner.history(ctx)
		return snapshotMsg{devices: devices, peers: peers, history: history, err: errors.Join(deviceErr, peerErr, historyErr)}
	}
}

func loadCapabilities(owner *ownerClient, id string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		caps, err := owner.capabilities(ctx, id)
		return capabilitiesMsg{caps: caps, err: err}
	}
}

func toggleCapability(owner *ownerClient, id, name string, granted bool) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return grantMsg{err: owner.toggleGrant(ctx, id, name, granted)}
	}
}

func approveEnrollment(owner *ownerClient, id, keyPrefix string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return approvalMsg{id: id, err: owner.approve(ctx, id, keyPrefix)}
	}
}

func rejectEnrollment(owner *ownerClient, id string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return approvalMsg{id: id, rejected: true, err: owner.reject(ctx, id)}
	}
}

func openEnrollmentWindow(owner *ownerClient) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return actionFinishedMsg{err: owner.allowRequests(ctx, "5m")}
	}
}

func submitOwnerCommand(owner *ownerClient, text string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		reply, err := owner.submit(ctx, text)
		return submitMsg{reply: reply, err: err}
	}
}

func pollCommand(owner *ownerClient, id string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		reply, err := owner.command(ctx, id)
		return commandUpdateMsg{reply: reply, err: err}
	}
}

func commandDone(status command.CommandStatus) bool {
	return len(command.GetTransitions()[status]) == 0
}

func (m model) selectedDevice() (device.Device, bool) {
	for _, d := range m.devices {
		if d.ID == m.selected {
			return d, true
		}
	}
	return device.Device{}, false
}

func (m model) updateHistory(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	items := m.deviceHistory()
	switch key.String() {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "b", "esc":
		m.page = "agent-detail"
		return m, nil
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(items)-1 {
			m.cursor++
		}
	case "enter":
		if m.cursor < len(items) {
			m.currentCommand = &items[m.cursor]
			m.currentReply = api.Reply{}
			m.resultBack = "history"
			m.page = "command-result"
			m.busy = true
			return m, pollCommand(m.owner, m.currentCommand.ID)
		}
	}
	return m, nil
}

func (m model) deviceHistory() []command.Command {
	var items []command.Command
	for _, item := range m.history {
		if item.TargetDevice == m.selected {
			items = append(items, item)
		}
	}
	return items
}

func (m model) pendingPeers() []coordinator.Peer {
	var pending []coordinator.Peer
	for _, peer := range m.peers {
		if peer.State == coordinator.Pending {
			pending = append(pending, peer)
		}
	}
	return pending
}

func (m model) updatePending(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	items := m.pendingPeers()
	if m.confirmRejection {
		switch key.String() {
		case "y", "enter":
			m.busy = true
			return m, rejectEnrollment(m.owner, m.approvalID)
		case "n", "esc":
			m.confirmRejection = false
			m.approvalID = ""
			m.message = "Rejection cancelled."
		}
		return m, nil
	}
	if m.confirmApproval {
		switch key.String() {
		case "enter":
			if len(m.approvalKey) < 12 || !strings.HasPrefix(m.approvalFingerprint, strings.ToLower(m.approvalKey)) {
				m.message = "Enter at least the first 12 matching characters shown on the agent."
				return m, nil
			}
			m.busy = true
			return m, approveEnrollment(m.owner, m.approvalID, strings.ToLower(m.approvalKey))
		case "esc":
			m.confirmApproval = false
			m.approvalID, m.approvalKey, m.approvalFingerprint = "", "", ""
			m.message = "Approval cancelled."
		case "backspace":
			if len(m.approvalKey) > 0 {
				m.approvalKey = m.approvalKey[:len(m.approvalKey)-1]
			}
		default:
			if text := tea.Key(key).Text; text != "" && len(m.approvalKey)+len(text) <= 64 {
				m.approvalKey += text
			}
		}
		return m, nil
	}
	switch key.String() {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "b", "esc":
		m.page = "home"
		return m, nil
	case "r":
		m.busy = true
		return m, loadSnapshot(m.owner)
	case "w":
		m.busy = true
		m.message = "Opening approval-only enrollment for 5 minutes…"
		return m, openEnrollmentWindow(m.owner)
	case "x":
		if m.cursor < len(items) {
			m.confirmRejection = true
			m.approvalID = items[m.cursor].ID
			m.message = fmt.Sprintf("Reject pending enrollment for %s? Type y to reject or n to cancel.", m.approvalID)
		}
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(items)-1 {
			m.cursor++
		}
	case "enter":
		if m.cursor < len(items) {
			peer := items[m.cursor]
			m.confirmApproval = true
			m.approvalID, m.approvalKey, m.approvalFingerprint = peer.ID, "", peer.KeyFingerprint
			m.message = fmt.Sprintf("Compare this key with the agent. Type its first 12 matching characters, then press Enter. Esc cancels.\n%s", peer.KeyFingerprint)
		}
	}
	return m, nil
}

func (m model) updateGatewayPage(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	choices := actionsFor("gateway")
	switch key.String() {
	case "b", "esc":
		m.page = "home"
		return m, nil
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(choices)-1 {
			m.cursor++
		}
	case "enter":
		if m.cursor < len(choices) {
			choice := choices[m.cursor]
			if choice.form != "" {
				m.form = m.gatewayForm(choice.form)
				m.message = ""
				return m, nil
			}
			m.busy = true
			m.message = "Running " + choice.label + "…"
			return m, runCommand(choice.args, choice.interactive)
		}
	case "q", "ctrl+c":
		return m, tea.Quit
	case "s":
		m.page, m.service, m.cursor = "services", 0, 0
	}
	return m, nil
}

func (m model) updateServicePage(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "b", "esc":
		m.page = "home"
		return m, nil
	case "q", "ctrl+c":
		return m, tea.Quit
	case "left", "h":
		if m.service > 0 {
			m.service--
			m.cursor = 0
		}
	case "right", "l":
		if m.service < 1 {
			m.service++
			m.cursor = 0
		}
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(actionsFor(services[m.service]))-1 {
			m.cursor++
		}
	case "enter":
		choices := actionsFor(services[m.service])
		if m.cursor >= len(choices) {
			return m, nil
		}
		choice := choices[m.cursor]
		if choice.form != "" {
			m.form = newForm(choice.form)
			return m, nil
		}
		m.busy = true
		m.message = "Running " + choice.label + "…"
		return m, runCommand(choice.args, choice.interactive)
	case "g":
		m.page, m.cursor = "gateway", 0
	}
	return m, nil
}

func (m model) updateAgentList(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "r":
		m.busy = true
		return m, loadSnapshot(m.owner)
	case "g":
		m.page, m.cursor = "gateway", 0
		return m, nil
	case "s":
		m.page, m.cursor, m.service = "services", 0, 0
		return m, nil
	case "a":
		m.page, m.cursor = "agents", 0
		return m, nil
	case "p":
		m.page, m.cursor = "pending", 0
		return m, nil
	case "b", "esc":
		m.page = "home"
		return m, nil
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		limit := len(m.devices) - 1
		if m.page == "home" && limit > 5 {
			limit = 5
		}
		if m.cursor < limit {
			m.cursor++
		}
	case "enter":
		if m.cursor < len(m.devices) {
			m.selected = m.devices[m.cursor].ID
			m.page, m.cursor = "agent-detail", 0
		}
	}
	return m, nil
}

func (m model) updateAgentDetail(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "b", "esc":
		m.page = "agents"
		return m, nil
	case "c":
		m.busy = true
		return m, loadCapabilities(m.owner, m.selected)
	case "x":
		m.commandText = ""
		m.page = "command"
		return m, nil
	case "h":
		m.page = "history"
		m.cursor = 0
		return m, nil
	case "r":
		m.busy = true
		return m, loadSnapshot(m.owner)
	}
	return m, nil
}

func (m model) updateCapabilities(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.confirmGrant {
		switch key.String() {
		case "y":
			cap := m.caps[m.cursor]
			m.busy = true
			return m, toggleCapability(m.owner, m.selected, cap.Name, !cap.Granted)
		case "n", "esc":
			m.confirmGrant = false
			m.message = ""
		}
		return m, nil
	}
	switch key.String() {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "b", "esc":
		m.page = "agent-detail"
		return m, nil
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(m.caps)-1 {
			m.cursor++
		}
	case "g":
		if m.cursor < len(m.caps) {
			cap := m.caps[m.cursor]
			action := "grant"
			if cap.Granted {
				action = "revoke"
			}
			m.confirmGrant = true
			m.message = fmt.Sprintf("Type y to %s %s on %s; n cancels.", action, cap.Name, m.selected)
		}
	}
	return m, nil
}

func (m model) updateCommandForm(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "esc":
		m.page = "agent-detail"
		m.message = ""
		return m, nil
	case "backspace":
		chars := []rune(m.commandText)
		if len(chars) > 0 {
			m.commandText = string(chars[:len(chars)-1])
		}
	case "enter":
		text := strings.TrimSpace(m.commandText)
		if text == "" {
			m.message = "Enter a command such as system status."
			return m, nil
		}
		tokens, err := command.Tokenizer(text)
		if err != nil {
			m.message = err.Error()
			return m, nil
		}
		hasDevice := false
		for _, token := range tokens {
			if token == "--device" {
				hasDevice = true
				break
			}
		}
		if !hasDevice {
			text += " --device " + m.selected
		}
		parsed, err := command.ParseRequest(text)
		if err != nil {
			m.message = err.Error()
			return m, nil
		}
		if parsed.TargetDevice != m.selected {
			m.message = "Command target differs from the selected agent. Remove --device or select that agent."
			return m, nil
		}
		m.message = ""
		m.page = "command-result"
		m.resultBack = "agent-detail"
		m.currentCommand = nil
		m.currentReply = api.Reply{}
		m.result = "Submitting command…"
		m.busy = true
		return m, submitOwnerCommand(m.owner, text)
	default:
		if text := tea.Key(key).Text; text != "" {
			m.commandText += text
			m.message = ""
		}
	}
	return m, nil
}

func runCommand(args []string, interactive bool) tea.Cmd {
	return func() tea.Msg {
		binary, err := os.Executable()
		if err != nil {
			return commandOutputMsg{err: fmt.Errorf("could not locate ccctl: %w", err)}
		}
		cmd := exec.Command(binary, args...)
		if interactive {
			return tea.ExecProcess(cmd, func(err error) tea.Msg { return actionFinishedMsg{err: err} })()
		}
		output, err := cmd.CombinedOutput()
		return commandOutputMsg{output: string(output), err: err}
	}
}

func (m model) updateForm(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	form := m.form
	switch key.String() {
	case "esc":
		m.form = nil
		return m, nil
	case "tab", "down":
		if form.cursor < len(form.fields)-1 {
			form.cursor++
		}
	case "shift+tab", "up":
		if form.cursor > 0 {
			form.cursor--
		}
	case "backspace":
		current := &form.fields[form.cursor]
		chars := []rune(current.value)
		if len(chars) > 0 {
			current.value = string(chars[:len(chars)-1])
		}
	case "enter":
		current := form.fields[form.cursor]
		if current.required && strings.TrimSpace(current.value) == "" {
			m.message = current.label + " is required."
			return m, nil
		}
		if form.cursor < len(form.fields)-1 {
			form.cursor++
			m.message = ""
			return m, nil
		}
		if strings.HasPrefix(form.kind, "gateway-") {
			settings := gatewaySettingsFromForm(m.gateway, form)
			if err := validateGatewaySettings(settings); err != nil {
				m.message = err.Error()
				return m, nil
			}
			if form.kind == "gateway-install" && !(path.IsAbs(settings.State) && strings.HasPrefix(path.Clean(settings.State), "/var/lib/")) {
				m.message = "Installed gateway state must be under /var/lib so the service manager can protect and persist it."
				return m, nil
			}
			if err := saveGatewaySettings(m.settingsPath, settings); err != nil {
				m.message = "Could not save gateway settings: " + err.Error()
				return m, nil
			}
			m.gateway = settings
			if form.kind == "gateway-settings" {
				m.form = nil
				m.showResult = true
				m.result = "Gateway settings saved to " + m.settingsPath
				return m, nil
			}
		}
		args, err := formArgs(form)
		if err != nil {
			m.message = err.Error()
			return m, nil
		}
		m.form = nil
		m.busy = true
		m.message = "Running " + form.title + "…"
		return m, runCommand(args, form.kind == "agent-install" || form.kind == "gateway-run")
	default:
		value := tea.Key(key).Text
		if value != "" {
			form.fields[form.cursor].value += value
			m.message = ""
		}
	}
	return m, nil
}

func newForm(name string) *inputForm {
	switch name {
	case "agent-install":
		return &inputForm{kind: name, title: "Install paired agent", help: "Join token is passed to the existing installer; it is not shown on screen.", fields: []inputField{
			{name: "join", label: "Join token", required: true, secret: true},
			{name: "id", label: "Device ID", required: true},
			{name: "url", label: "Coordinator URL (optional)"},
			{name: "root", label: "Shared folder (optional)"},
			{name: "plugins", label: "Plugin folder (optional)"},
		}}
	case "agent-auto-install":
		return &inputForm{kind: name, title: "Request agent enrollment", help: "Uses a trusted coordinator CA fingerprint; the coordinator owner must still approve this device.", fields: []inputField{
			{name: "id", label: "Device ID", required: true},
			{name: "url", label: "Coordinator URL (optional)"},
			{name: "ca", label: "Trusted coordinator CA fingerprint", required: true},
			{name: "root", label: "Shared folder (optional)"},
			{name: "plugins", label: "Plugin folder (optional)"},
		}}
	case "agent-config":
		return &inputForm{kind: name, title: "Configure local agent service", help: "Updates the paired agent service on this host. Blank folder fields disable those features.", fields: []inputField{
			{name: "url", label: "Coordinator URL (optional)"},
			{name: "root", label: "Shared folder (optional)"},
			{name: "plugins", label: "Plugin folder (optional)"},
		}}
	case "gateway-bootstrap":
		return &inputForm{kind: name, title: "Bootstrap gateway administrator", help: "Credential will be printed once after successful bootstrap.", fields: []inputField{
			{name: "state", label: "Private state directory", value: gatewayStateDefault(), required: true},
		}}
	case "gateway-check":
		return &inputForm{kind: name, title: "Check gateway", help: "Checks local gateway bootstrap state and Owner API socket.", fields: []inputField{
			{name: "state", label: "Private state directory", value: gatewayStateDefault(), required: true},
			{name: "socket", label: "Owner API socket", value: local.DefaultSocket(), required: true},
		}}
	case "gateway-run":
		return &inputForm{kind: name, title: "Run gateway Web service", help: "Defaults to loopback; use a TLS reverse proxy for remote access.", fields: []inputField{
			{name: "state", label: "Private state directory", value: gatewayStateDefault(), required: true},
			{name: "socket", label: "Owner API socket", value: local.DefaultSocket(), required: true},
			{name: "listen", label: "Listen address", value: "127.0.0.1:8787", required: true},
			{name: "origin", label: "Allowed browser origin", value: "http://localhost:8787", required: true},
		}}
	case "gateway-settings":
		return &inputForm{kind: name, title: "Gateway settings", help: "Saved to your per-user CommandCenter config.", fields: gatewayFields()}
	case "gateway-install":
		return &inputForm{kind: name, title: "Install/reconfigure gateway service", help: "The service runs as ccgateway; persistent state must stay under /var/lib.", fields: gatewayFields()}
	default:
		return &inputForm{kind: name, title: "Setup", help: "Unknown setup form."}
	}
}

func gatewayFields() []inputField {
	return []inputField{
		{name: "state", label: "Private state directory", value: gatewayStateDefault(), required: true},
		{name: "socket", label: "Owner API socket", value: local.DefaultSocket(), required: true},
		{name: "listen", label: "Listen address", value: "127.0.0.1:8787", required: true},
		{name: "origin", label: "Allowed browser origin", value: "http://localhost:8787", required: true},
	}
}

func (m model) gatewayForm(kind string) *inputForm {
	form := newForm(kind)
	settings := m.gateway
	if kind == "gateway-install" && settings.State == gatewayStateDefault() {
		settings.State = "/var/lib/commandcenter-gateway"
	}
	for i := range form.fields {
		switch form.fields[i].name {
		case "state":
			form.fields[i].value = settings.State
		case "socket":
			form.fields[i].value = settings.Socket
		case "listen":
			form.fields[i].value = settings.Listen
		case "origin":
			form.fields[i].value = settings.Origin
		}
	}
	return form
}

func gatewaySettingsFromForm(current gatewaySettings, form *inputForm) gatewaySettings {
	for _, field := range form.fields {
		switch field.name {
		case "state":
			current.State = strings.TrimSpace(field.value)
		case "socket":
			current.Socket = strings.TrimSpace(field.value)
		case "listen":
			current.Listen = strings.TrimSpace(field.value)
		case "origin":
			current.Origin = strings.TrimSpace(field.value)
		}
	}
	return current
}

func gatewayStateDefault() string {
	if state := os.Getenv("STATE_DIRECTORY"); state != "" {
		return state
	}
	return "gateway-state"
}

func formArgs(form *inputForm) ([]string, error) {
	values := make(map[string]string, len(form.fields))
	for _, field := range form.fields {
		if field.required && strings.TrimSpace(field.value) == "" {
			return nil, fmt.Errorf("%s is required", field.label)
		}
		values[field.name] = strings.TrimSpace(field.value)
	}
	addOptional := func(args []string, name, flag string) []string {
		if values[name] != "" {
			return append(args, flag, values[name])
		}
		return args
	}
	switch form.kind {
	case "agent-install":
		args := []string{"install", "agent", "-join", values["join"], "-id", values["id"]}
		args = addOptional(args, "url", "-url")
		args = addOptional(args, "root", "-root")
		args = addOptional(args, "plugins", "-plugins")
		return args, nil
	case "agent-config":
		args := []string{"install", "agent"}
		args = addOptional(args, "url", "-url")
		args = addOptional(args, "root", "-root")
		args = addOptional(args, "plugins", "-plugins")
		return args, nil
	case "agent-auto-install":
		args := []string{"install", "agent", "-auto-enroll", "-id", values["id"], "-ca", values["ca"]}
		args = addOptional(args, "url", "-url")
		args = addOptional(args, "root", "-root")
		args = addOptional(args, "plugins", "-plugins")
		return args, nil
	case "gateway-bootstrap":
		return []string{"gateway", "bootstrap-admin", "-state", values["state"]}, nil
	case "gateway-check":
		return []string{"gateway", "check", "-state", values["state"], "-socket", values["socket"]}, nil
	case "gateway-run":
		return []string{"gateway", "run", "-state", values["state"], "-socket", values["socket"], "-listen", values["listen"], "-origin", values["origin"]}, nil
	case "gateway-settings":
		return nil, nil
	case "gateway-install":
		return []string{"install", "gateway", "-state", values["state"], "-socket", values["socket"], "-listen", values["listen"], "-origin", values["origin"]}, nil
	default:
		return nil, fmt.Errorf("unknown setup form %q", form.title)
	}
}

func (m model) View() tea.View {
	if m.showResult {
		var b strings.Builder
		fmt.Fprintln(&b, "CommandCenter · result")
		fmt.Fprintln(&b, "──────────────────────────────────")
		fmt.Fprintln(&b, m.result)
		fmt.Fprintln(&b, "\nEnter/Esc return · q quit")
		view := tea.NewView(b.String())
		view.AltScreen = true
		return view
	}
	if m.form != nil {
		return m.formView()
	}
	switch m.page {
	case "home":
		return m.overviewView()
	case "agents":
		return m.agentsView()
	case "agent-detail":
		return m.agentDetailView()
	case "capabilities":
		return m.capabilitiesView()
	case "command":
		return m.commandView()
	case "command-result":
		return m.commandResultView()
	case "history":
		return m.historyView()
	case "pending":
		return m.pendingView()
	case "gateway":
		return m.gatewayView()
	}
	service := services[m.service]
	choices := actionsFor(service)
	var b strings.Builder
	fmt.Fprintln(&b, "CommandCenter · terminal dashboard")
	fmt.Fprintln(&b, "──────────────────────────────────")
	fmt.Fprintf(&b, "Service: %s   (←/→ to switch)\n\n", service)
	fmt.Fprintln(&b, "Actions")
	for i, choice := range choices {
		marker := "  "
		if i == m.cursor {
			marker = "› "
		}
		fmt.Fprintf(&b, "%s%s\n", marker, choice.label)
	}
	fmt.Fprintln(&b)
	if m.message != "" {
		fmt.Fprintf(&b, "%s\n\n", m.message)
	}
	fmt.Fprintln(&b, "↑/↓ move · Enter run · ? help · q quit")
	view := tea.NewView(b.String())
	view.AltScreen = true
	return view
}

func (m model) overviewView() tea.View {
	var b strings.Builder
	fmt.Fprintln(&b, "CommandCenter · Overview")
	fmt.Fprintln(&b, "────────────────────────")
	online, pending, active := 0, 0, 0
	for _, d := range m.devices {
		if d.Status == device.ONLINE {
			online++
		}
	}
	for _, peer := range m.peers {
		if peer.State == coordinator.Pending {
			pending++
		}
	}
	for _, item := range m.history {
		if !commandDone(item.Status) {
			active++
		}
	}
	fmt.Fprintf(&b, "Agents: %d online / %d total · Pending enrollments: %d · Active commands: %d\n\n", online, len(m.devices), pending, active)
	fmt.Fprintln(&b, "Recent agents")
	m.writeDeviceList(&b)
	if m.message != "" {
		fmt.Fprintf(&b, "\n%s\n", m.message)
	}
	fmt.Fprintln(&b, "\nEnter agent · a all agents · p pending enrollments · g gateway · s service controls · r refresh · q quit")
	return altView(b.String())
}

func (m model) agentsView() tea.View {
	var b strings.Builder
	fmt.Fprintln(&b, "CommandCenter · Agents")
	fmt.Fprintln(&b, "──────────────────────")
	m.writeDeviceList(&b)
	if m.message != "" {
		fmt.Fprintf(&b, "\n%s\n", m.message)
	}
	fmt.Fprintln(&b, "\n↑/↓ select · Enter details · r refresh · b overview · q quit")
	return altView(b.String())
}

func (m model) writeDeviceList(b *strings.Builder) {
	if len(m.devices) == 0 {
		fmt.Fprintln(b, "  No approved agents are registered.")
		return
	}
	limit := len(m.devices)
	if m.page == "home" && limit > 6 {
		limit = 6
	}
	for i, d := range m.devices[:limit] {
		marker := "  "
		if i == m.cursor {
			marker = "› "
		}
		seen := "never"
		if !d.LastHeartbeat.IsZero() {
			seen = d.LastHeartbeat.Local().Format("Jan 02 15:04:05")
		}
		fmt.Fprintf(b, "%s%-16s %-8s %-12s last seen %s\n", marker, d.ID, d.Status, d.OS, seen)
	}
}

func (m model) agentDetailView() tea.View {
	var b strings.Builder
	d, ok := m.selectedDevice()
	fmt.Fprintf(&b, "CommandCenter · Agent %s\n", m.selected)
	fmt.Fprintln(&b, "────────────────────────────")
	if !ok {
		fmt.Fprintln(&b, "Agent is no longer in the coordinator's device list.")
	} else {
		seen := "never"
		if !d.LastHeartbeat.IsZero() {
			seen = d.LastHeartbeat.Local().Format(time.RFC1123)
		}
		fmt.Fprintf(&b, "Name: %s\nOS: %s\nStatus: %s\nLast heartbeat: %s\n", d.Name, d.OS, d.Status, seen)
	}
	fmt.Fprintln(&b, "Configuration: connection keys and local folders are managed on the agent host.")
	fmt.Fprintln(&b, "\nActions")
	fmt.Fprintln(&b, "  c  capabilities and grants")
	fmt.Fprintln(&b, "  x  send an individual command")
	fmt.Fprintln(&b, "  h  command history for this agent")
	fmt.Fprintln(&b, "  r  refresh coordinator data")
	if m.message != "" {
		fmt.Fprintf(&b, "\n%s\n", m.message)
	}
	fmt.Fprintln(&b, "\nb back · q quit")
	return altView(b.String())
}

func (m model) capabilitiesView() tea.View {
	var b strings.Builder
	fmt.Fprintf(&b, "CommandCenter · Capabilities for %s\n", m.selected)
	fmt.Fprintln(&b, "──────────────────────────────────")
	if len(m.caps) == 0 {
		fmt.Fprintln(&b, "No capabilities have been declared.")
	}
	for i, cap := range m.caps {
		marker := "  "
		if i == m.cursor {
			marker = "› "
		}
		granted := "not granted"
		if cap.Granted {
			granted = "GRANTED"
		}
		fmt.Fprintf(&b, "%s%-24s [%s · %s]\n", marker, cap.Name, cap.Risk, granted)
		if cap.Description != "" {
			fmt.Fprintf(&b, "    %s\n", cap.Description)
		}
		if len(cap.Options) > 0 {
			options := make([]string, len(cap.Options))
			for i, option := range cap.Options {
				options[i] = option.Name
			}
			fmt.Fprintf(&b, "    options: %s\n", strings.Join(options, ", "))
		}
	}
	if m.confirmGrant {
		fmt.Fprintf(&b, "\n%s\n", m.message)
	}
	fmt.Fprintln(&b, "\n↑/↓ select · g grant/revoke (confirm) · b back · q quit")
	return altView(b.String())
}

func (m model) commandView() tea.View {
	var b strings.Builder
	fmt.Fprintf(&b, "CommandCenter · Command for %s\n", m.selected)
	fmt.Fprintln(&b, "───────────────────────────────")
	fmt.Fprintln(&b, "Enter a domain and operation; the selected agent is added automatically.")
	fmt.Fprintln(&b, "Examples: system status · process list · files search --path \"C:\\Shared\"")
	fmt.Fprintf(&b, "\n> %s█\n", m.commandText)
	if m.message != "" {
		fmt.Fprintf(&b, "\n%s\n", m.message)
	}
	fmt.Fprintln(&b, "\nEnter submit · Backspace edit · Esc agent details")
	return altView(b.String())
}

func (m model) commandResultView() tea.View {
	var b strings.Builder
	fmt.Fprintln(&b, "CommandCenter · Command result")
	fmt.Fprintln(&b, "───────────────────────────────")
	if m.currentCommand == nil {
		fmt.Fprintln(&b, m.result)
	} else {
		c := m.currentCommand
		fmt.Fprintf(&b, "ID: %s\nTarget: %s\nStatus: %s\n", c.ID, c.TargetDevice, c.Status)
		if c.ProgressMessage != "" {
			fmt.Fprintf(&b, "Progress: %d%% · %s\n", c.Progress, c.ProgressMessage)
		}
		if m.currentReply.Result != nil {
			fmt.Fprintf(&b, "\n%s\n", m.currentReply.Result.Output)
			if m.currentReply.Result.Error != "" {
				fmt.Fprintf(&b, "Error: %s\n", m.currentReply.Result.Error)
			}
		} else if !commandDone(c.Status) {
			fmt.Fprintln(&b, "\nWaiting for the agent…")
		}
	}
	if m.message != "" {
		fmt.Fprintf(&b, "\n%s\n", m.message)
	}
	fmt.Fprintln(&b, "\nEsc agent details · q quit")
	return altView(b.String())
}

func (m model) historyView() tea.View {
	items := m.deviceHistory()
	var b strings.Builder
	fmt.Fprintf(&b, "CommandCenter · History for %s\n", m.selected)
	fmt.Fprintln(&b, "───────────────────────────────")
	if len(items) == 0 {
		fmt.Fprintln(&b, "No recent commands for this agent.")
	}
	for i, item := range items {
		marker := "  "
		if i == m.cursor {
			marker = "› "
		}
		fmt.Fprintf(&b, "%s%-20s %-12s %s %s\n", marker, item.ID, item.Status, item.Domain, item.Operation)
	}
	fmt.Fprintln(&b, "\n↑/↓ select · Enter inspect · b agent details")
	return altView(b.String())
}

func (m model) pendingView() tea.View {
	items := m.pendingPeers()
	var b strings.Builder
	fmt.Fprintln(&b, "CommandCenter · Pending enrollments")
	fmt.Fprintln(&b, "──────────────────────────────────")
	if len(items) == 0 {
		fmt.Fprintln(&b, "No devices are waiting for approval.")
	}
	for i, peer := range items {
		marker := "  "
		if i == m.cursor {
			marker = "› "
		}
		fingerprint := peer.KeyFingerprint
		if len(fingerprint) > 12 {
			fingerprint = fingerprint[:12]
		}
		fmt.Fprintf(&b, "%s%-18s key %s\n", marker, peer.ID, fingerprint)
	}
	if m.confirmApproval || m.message != "" {
		fmt.Fprintf(&b, "\n%s\n", m.message)
		if m.confirmApproval {
			fmt.Fprintf(&b, "Typed fingerprint: %s\n", m.approvalKey)
		}
	}
	fmt.Fprintln(&b, "\n↑/↓ select · Enter review · x reject · w allow requests 5m · r refresh · b overview · q quit")
	return altView(b.String())
}

func (m model) gatewayView() tea.View {
	var b strings.Builder
	fmt.Fprintln(&b, "CommandCenter · Gateway")
	fmt.Fprintln(&b, "────────────────────────")
	for i, choice := range actionsFor("gateway") {
		marker := "  "
		if i == m.cursor {
			marker = "› "
		}
		fmt.Fprintf(&b, "%s%s\n", marker, choice.label)
	}
	fmt.Fprintf(&b, "\nSaved settings: %s · %s · %s\n", m.gateway.State, m.gateway.Listen, m.gateway.Origin)
	fmt.Fprintln(&b, "The installed gateway service uses the same saved settings.")
	fmt.Fprintln(&b, "↑/↓ select · Enter open · s service controls · b overview")
	return altView(b.String())
}

func altView(content string) tea.View {
	view := tea.NewView(content)
	view.AltScreen = true
	return view
}

func (m model) formView() tea.View {
	form := m.form
	var b strings.Builder
	fmt.Fprintf(&b, "CommandCenter · %s\n", form.title)
	fmt.Fprintln(&b, "──────────────────────────────────")
	fmt.Fprintf(&b, "%s\n\n", form.help)
	for i, field := range form.fields {
		marker := "  "
		if i == form.cursor {
			marker = "› "
		}
		value := field.value
		if field.secret && value != "" {
			value = strings.Repeat("•", len([]rune(value)))
		}
		if value == "" {
			value = "(empty)"
		}
		fmt.Fprintf(&b, "%s%s: %s\n", marker, field.label, value)
	}
	if m.message != "" {
		fmt.Fprintf(&b, "\n%s\n", m.message)
	}
	fmt.Fprintln(&b, "\nType to edit · Tab/↑/↓ next field · Enter continue/run · Esc back")
	view := tea.NewView(b.String())
	view.AltScreen = true
	return view
}

func actionsFor(service string) []action {
	switch service {
	case "coordinator":
		return []action{
			{label: "Install coordinator", args: []string{"install", "coordinator"}},
			{label: "Status", args: []string{"status", "coordinator"}},
			{label: "Start", args: []string{"start", "coordinator"}},
			{label: "Stop", args: []string{"stop", "coordinator"}},
			{label: "Restart", args: []string{"restart", "coordinator"}},
			{label: "Follow logs", args: []string{"logs", "coordinator"}, interactive: true},
			{label: "Uninstall (data is kept)", args: []string{"uninstall", "coordinator"}},
		}
	case "agent":
		return []action{
			{label: "Automatic enrollment (approve on coordinator)", form: "agent-auto-install", interactive: true},
			{label: "Install paired agent", form: "agent-install", interactive: true},
			{label: "Configure local agent service", form: "agent-config"},
			{label: "Status", args: []string{"status", "agent"}},
			{label: "Start", args: []string{"start", "agent"}},
			{label: "Stop", args: []string{"stop", "agent"}},
			{label: "Restart", args: []string{"restart", "agent"}},
			{label: "Follow logs", args: []string{"logs", "agent"}, interactive: true},
			{label: "Uninstall (data is kept)", args: []string{"uninstall", "agent"}},
		}
	case "gateway":
		return []action{
			{label: "Configure gateway settings", form: "gateway-settings"},
			{label: "Bootstrap first administrator", form: "gateway-bootstrap"},
			{label: "Check gateway and Owner API", form: "gateway-check"},
			{label: "Run gateway Web service", form: "gateway-run", interactive: true},
			{label: "Install/reconfigure gateway service", form: "gateway-install"},
			{label: "Service status", args: []string{"status", "gateway"}},
			{label: "Start service", args: []string{"start", "gateway"}},
			{label: "Stop service", args: []string{"stop", "gateway"}},
			{label: "Restart service", args: []string{"restart", "gateway"}},
			{label: "Follow service logs", args: []string{"logs", "gateway"}, interactive: true},
			{label: "Uninstall service (data is kept)", args: []string{"uninstall", "gateway"}},
		}
	default:
		return nil
	}
}
