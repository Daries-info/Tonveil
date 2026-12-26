package api

import (
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/oapi-codegen/nullable"

	"github.com/Daries-info/Tonveil/pkg/backup"
	"github.com/Daries-info/Tonveil/pkg/storage"
)

// backupState describes the backup without its secrets.
func (s *Server) backupState(c echo.Context, emergencyKey string) error {
	state, err := s.backup.State(c.Request().Context())
	if err != nil {
		return err
	}
	var answer Backup
	if err := convert(struct {
		backup.Settings
		Configured bool     `json:"configured"`
		Running    bool     `json:"running"`
		Warnings   []string `json:"warnings"`
	}{state.Settings, state.Configured, state.Running, state.Warnings}, &answer); err != nil {
		return err
	}
	answer.KeyId, answer.EmergencyKey = optional(state.KeyID), optional(emergencyKey)
	answer.NextRunAt = nullableOf(utcOf(state.NextRunAt))
	answer.LastStartedAt, answer.LastFinishedAt = nullableOf(utcOf(state.StartedAt)), nullableOf(utcOf(state.FinishedAt))
	answer.LastStatus, answer.LastError = optional(state.Status), optional(state.Error)
	answer.LastSnapshot = optional(state.Snapshot)
	if state.Login != "" {
		answer.Login = nullable.NewNullableWithValue(BackupLogin(state.Login))
	} else {
		answer.Login = nullable.NewNullNullable[BackupLogin]()
	}
	return c.JSON(http.StatusOK, answer)
}

// loginOf takes the secrets out of a request, which convert leaves out.
func loginOf(t BackupTarget) backup.Login {
	return backup.Login{Password: valueOr(t.Password, ""), PrivateKey: valueOr(t.PrivateKey, "")}
}

// optional is null for an empty text.
func optional(v string) nullable.Nullable[string] {
	if v == "" {
		return nullable.NewNullNullable[string]()
	}
	return nullable.NewNullableWithValue(v)
}

func (s *Server) GetBackup(c echo.Context) error { return s.backupState(c, "") }

// SetBackup changes the settings. Passphrases and keys go neither into an
// answer, except the new emergency key, nor into the audit log.
func (s *Server) SetBackup(c echo.Context) error {
	req, err := decode[BackupSet](c)
	if err != nil {
		return err
	}
	ctx := c.Request().Context()
	state, err := s.backup.State(ctx)
	if err != nil {
		return err
	}
	before := state.Settings
	settings := before
	// Fields that are not sent keep their value; lists are replaced as a whole.
	settings.Contents.MediaTypes, settings.Contents.LocationIDs = nil, nil
	// A target is taken as a whole; what belongs to the same server and is
	// left out is filled in by the backup.
	if req.Target != nil {
		settings.Target = backup.Target{}
	}
	if err := convert(req, &settings); err != nil {
		return err
	}
	if req.Target != nil {
		settings.Target.Login = loginOf(*req.Target)
	}
	if req.Contents == nil || req.Contents.MediaTypes == nil {
		settings.Contents.MediaTypes = before.Contents.MediaTypes
	}
	if req.Contents == nil || req.Contents.LocationIds == nil {
		settings.Contents.LocationIDs = before.Contents.LocationIDs
	}
	change := backup.Change{
		Settings:      settings,
		Passphrase:    valueOr(req.Passphrase, ""),
		OldPassphrase: valueOr(req.OldPassphrase, ""),
		EmergencyKey:  valueOr(req.EmergencyKey, ""),
		NewKey:        valueOr(req.NewKey, false),
		Adopt:         valueOr(req.Adopt, false),
	}
	emergencyKey, err := s.backup.Configure(ctx, change, func(q storage.Queries, after backup.Settings) error {
		changes := diff(before, after)
		if change.Passphrase != "" || change.NewKey {
			changes["key"] = "changed"
		}
		if req.Target != nil && loginOf(*req.Target) != (backup.Login{}) {
			changes["login"] = "changed"
		}
		return audit(ctx, q, c, "backup.update", "backup", "", changes)
	})
	if err != nil {
		return err
	}
	return s.backupState(c, emergencyKey)
}

func (s *Server) RunBackup(c echo.Context) error {
	ctx := c.Request().Context()
	if err := s.backup.Run(ctx); err != nil {
		return err
	}
	if err := s.store.InTx(ctx, func(q storage.Queries) error {
		return audit(ctx, q, c, "backup.run", "backup", "", map[string]any{})
	}); err != nil {
		return err
	}
	return c.NoContent(http.StatusAccepted)
}

func (s *Server) TestBackupTarget(c echo.Context) error {
	req, err := decode[BackupTest](c)
	if err != nil {
		return err
	}
	var target *backup.Target
	if req.Target != nil {
		target = &backup.Target{}
		if err := convert(req.Target, target); err != nil {
			return err
		}
		target.Login = loginOf(*req.Target)
	}
	result, err := s.backup.Test(c.Request().Context(), target)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, BackupTestResult{
		Owner:   BackupTestResultOwner(result.Owner),
		HostKey: optional(result.HostKey.Fingerprint), HostKeyType: optional(result.HostKey.Type),
	})
}

func (s *Server) ListBackupSnapshots(c echo.Context) error {
	found, err := s.backup.Snapshots(c.Request().Context())
	if err != nil {
		return err
	}
	answer := BackupSnapshots{Items: []BackupSnapshot{}}
	for _, f := range found {
		answer.Items = append(answer.Items, BackupSnapshot{
			Name: f.Name, CreatedAt: f.CreatedAt.UTC(), Encrypted: f.Encrypted, KeyId: optional(f.KeyID),
			Files: f.Files, Damaged: f.Damaged,
		})
	}
	return c.JSON(http.StatusOK, answer)
}
