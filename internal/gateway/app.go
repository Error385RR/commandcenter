package gateway

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"commandcenter/internal/api"
	"commandcenter/internal/command"
	"commandcenter/internal/coordinator"
	"commandcenter/internal/device"
)

type Application struct {
	auth  *Auth
	owner owner
}

func newApplication(auth *Auth, owner owner) *Application {
	return &Application{auth: auth, owner: owner}
}

func NewSocketApplication(auth *Auth, socketPath string) *Application {
	return newApplication(auth, newSocketOwner(socketPath))
}

func (a *Application) Login(credential string) (Session, error) { return a.auth.Login(credential) }
func (a *Application) Logout(session string) error              { return a.auth.Logout(session) }
func (a *Application) AuditEntries(session string) ([]AuditEntry, error) {
	return a.auth.AuditEntries(session)
}

func (a *Application) ValidateCSRF(session, supplied string) error {
	current, err := a.auth.Session(session)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(current.CSRFToken), []byte(supplied)) != 1 {
		return errors.New("invalid CSRF token")
	}
	return nil
}

func (a *Application) ListDevices(ctx context.Context, session string) ([]device.Device, error) {
	if _, err := a.auth.Require(session, DeviceRead); err != nil {
		return nil, err
	}
	var reply struct{ Devices []device.Device }
	err := a.owner.Request(ctx, http.MethodPost, "/commands", api.Submit{Text: "device list"}, &reply)
	return reply.Devices, err
}

func (a *Application) GetDevice(ctx context.Context, session, id string) (device.Device, error) {
	devices, err := a.ListDevices(ctx, session)
	if err != nil {
		return device.Device{}, err
	}
	for _, d := range devices {
		if d.ID == id {
			return d, nil
		}
	}
	return device.Device{}, errors.New("device not found")
}

func (a *Application) ListPeers(ctx context.Context, session string) ([]coordinator.Peer, error) {
	if _, err := a.auth.Require(session, EnrollmentRead); err != nil {
		return nil, err
	}
	var peers []coordinator.Peer
	err := a.owner.Request(ctx, http.MethodGet, "/admin/peers", nil, &peers)
	return peers, err
}

func (a *Application) Capabilities(ctx context.Context, session, deviceID string) ([]coordinator.Declared, error) {
	if _, err := a.auth.Require(session, CapabilityRead); err != nil {
		return nil, err
	}
	var caps []coordinator.Declared
	route := "/admin/capabilities?device=" + url.QueryEscape(deviceID)
	err := a.owner.Request(ctx, http.MethodGet, route, nil, &caps)
	return caps, err
}

func (a *Application) SubmitCommand(ctx context.Context, session, text string) (api.Reply, error) {
	principal, err := a.auth.Require(session, CommandSubmit)
	if err != nil {
		return api.Reply{}, err
	}
	if err := a.auth.Audit(principal.Principal.ID, "command.submit", "", "requested"); err != nil {
		return api.Reply{}, errors.New("could not write audit record; command was not sent")
	}
	var reply api.Reply
	err = a.owner.Request(ctx, http.MethodPost, "/commands", api.Submit{Text: text}, &reply)
	if err == nil {
		err = replyError(reply)
	}
	outcome := "succeeded"
	if err != nil {
		outcome = "failed"
	}
	target := ""
	if reply.Command != nil {
		target = reply.Command.ID
	}
	if auditErr := a.auth.Audit(principal.Principal.ID, "command.submit", target, outcome); auditErr != nil {
		if err != nil {
			return reply, errors.Join(err, auditErr)
		}
		return reply, errors.New("command may have been submitted, but its audit record could not be saved")
	}
	return reply, err
}

func (a *Application) GetCommand(ctx context.Context, session, id string) (api.Reply, error) {
	if _, err := a.auth.Require(session, CommandRead); err != nil {
		return api.Reply{}, err
	}
	var reply api.Reply
	err := a.owner.Request(ctx, http.MethodGet, "/commands/"+url.PathEscape(id), nil, &reply)
	return reply, err
}

func (a *Application) History(ctx context.Context, session string) ([]command.Command, error) {
	if _, err := a.auth.Require(session, HistoryRead); err != nil {
		return nil, err
	}
	var history []command.Command
	err := a.owner.Request(ctx, http.MethodGet, "/admin/history", nil, &history)
	return history, err
}

func (a *Application) ApproveDevice(ctx context.Context, session, id, keyPrefix string, confirmed bool) error {
	return a.sensitive(ctx, session, EnrollmentApprove, "peer.approve", id, confirmed, "/admin/approve", api.Action{DeviceID: id, Value: keyPrefix})
}

func (a *Application) RejectEnrollment(ctx context.Context, session, id string, confirmed bool) error {
	return a.sensitive(ctx, session, EnrollmentApprove, "peer.reject", id, confirmed, "/admin/reject", api.Action{DeviceID: id})
}

func (a *Application) RevokeDevice(ctx context.Context, session, id string, confirmed bool) error {
	return a.sensitive(ctx, session, DeviceRevoke, "peer.revoke", id, confirmed, "/admin/revoke", api.Action{DeviceID: id})
}

func (a *Application) GrantCapability(ctx context.Context, session, id, name string, confirmed bool) error {
	return a.sensitive(ctx, session, CapabilityGrant, "capability.grant", id+":"+name, confirmed, "/admin/grant", api.Action{DeviceID: id, Value: name})
}

func (a *Application) RevokeCapability(ctx context.Context, session, id, name string, confirmed bool) error {
	return a.sensitive(ctx, session, CapabilityGrant, "capability.revoke", id+":"+name, confirmed, "/admin/ungrant", api.Action{DeviceID: id, Value: name})
}

func (a *Application) CancelCommand(ctx context.Context, session, id string) error {
	actor, err := a.auth.Require(session, CommandCancel)
	if err != nil {
		return err
	}
	return a.mutate(ctx, actor.Principal.ID, "command.cancel", id, "/admin/cancel", api.Action{DeviceID: id})
}

func (a *Application) CreatePairing(ctx context.Context, session string, confirmed bool) (map[string]string, error) {
	principal, err := a.auth.Require(session, PairingCreate)
	if err != nil {
		return nil, err
	}
	if !confirmed {
		return nil, a.confirmationRequired(principal.Principal.ID, "pairing.create", "")
	}
	if err := a.auth.Audit(principal.Principal.ID, "pairing.create", "", "requested"); err != nil {
		return nil, errors.New("could not write audit record; operation was not sent")
	}
	var result map[string]string
	err = a.owner.Request(ctx, http.MethodPost, "/admin/token", api.Action{}, &result)
	outcome := "succeeded"
	if err != nil {
		outcome = "failed"
	}
	if auditErr := a.auth.Audit(principal.Principal.ID, "pairing.create", "", outcome); auditErr != nil {
		if err != nil {
			return nil, errors.Join(err, auditErr)
		}
		return nil, errors.New("pairing may have succeeded, but its audit record could not be saved")
	}
	return result, err
}

func (a *Application) CreateBackup(ctx context.Context, session string, confirmed bool) (map[string]string, error) {
	principal, err := a.auth.Require(session, BackupCreate)
	if err != nil {
		return nil, err
	}
	if !confirmed {
		return nil, a.confirmationRequired(principal.Principal.ID, "backup.create", "")
	}
	if err := a.auth.Audit(principal.Principal.ID, "backup.create", "", "requested"); err != nil {
		return nil, errors.New("could not write audit record; operation was not sent")
	}
	var result map[string]string
	err = a.owner.Request(ctx, http.MethodPost, "/admin/backup", api.Action{}, &result)
	outcome := "succeeded"
	if err != nil {
		outcome = "failed"
	}
	if auditErr := a.auth.Audit(principal.Principal.ID, "backup.create", "", outcome); auditErr != nil {
		if err != nil {
			return nil, errors.Join(err, auditErr)
		}
		return nil, errors.New("backup may have succeeded, but its audit record could not be saved")
	}
	return result, err
}

func (a *Application) Principals(session string) ([]Principal, error) {
	return a.auth.Principals(session)
}

func (a *Application) CreatePrincipal(session, id, role string) (string, error) {
	permissions, err := PermissionsForRole(role)
	if err != nil {
		return "", err
	}
	return a.auth.CreatePrincipal(session, id, permissions)
}

func (a *Application) RevokePrincipal(session, id string, confirmed bool) error {
	return a.auth.RevokePrincipal(session, id, confirmed)
}

func (a *Application) sensitive(ctx context.Context, session string, permission Permission, action, target string, confirmed bool, route string, input any) error {
	principal, err := a.auth.Require(session, permission)
	if err != nil {
		return err
	}
	if !confirmed {
		return a.confirmationRequired(principal.Principal.ID, action, target)
	}
	return a.mutate(ctx, principal.Principal.ID, action, target, route, input)
}

func (a *Application) confirmationRequired(actor, action, target string) error {
	if err := a.auth.Audit(actor, action, target, "confirmation_required"); err != nil {
		return errors.New("explicit confirmation is required; audit record could not be saved")
	}
	return errors.New("explicit confirmation is required")
}

func (a *Application) mutate(ctx context.Context, actor, action, target, route string, input any) error {
	if err := a.auth.Audit(actor, action, target, "requested"); err != nil {
		return errors.New("could not write audit record; operation was not sent")
	}
	err := a.owner.Request(ctx, http.MethodPost, route, input, nil)
	outcome := "succeeded"
	if err != nil {
		outcome = "failed"
	}
	if auditErr := a.auth.Audit(actor, action, target, outcome); auditErr != nil {
		if err != nil {
			return errors.Join(err, auditErr)
		}
		return errors.New("operation may have succeeded, but its audit record could not be saved")
	}
	return err
}

func replyError(reply api.Reply) error {
	if strings.TrimSpace(reply.Error) == "" {
		return nil
	}
	return errors.New(reply.Error)
}
