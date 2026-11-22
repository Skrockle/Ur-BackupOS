package state

import (
	"context"
	"database/sql"
	"errors"
	"ur-backupos/internal/access"
)

// Configuration registers PUBLIC metadata only. No backend/host action occurs.
// Exactly one object, with an optional schedule attached to a new policy.
type Configuration struct {
	Source    *Source
	Target    *Target
	Policy    *Policy
	Schedule  *Schedule
	Selection *SourceSelection
}

func (v Configuration) object() (action, id string, valid bool) {
	count := 0
	if v.Source != nil {
		count++
		action, id = "configuration.source-created", v.Source.ID
		valid = validSource(*v.Source)
	}
	if v.Target != nil {
		count++
		action, id = "configuration.target-created", v.Target.ID
		valid = validTarget(*v.Target)
	}
	if v.Policy != nil {
		count++
		action, id = "configuration.plan-created", v.Policy.ID
		valid = validPolicy(*v.Policy)
	}
	if v.Schedule != nil {
		if v.Policy == nil || v.Schedule.PolicyID != v.Policy.ID || v.Schedule.ID != v.Policy.ID {
			valid = false
		} else if _, err := v.Schedule.location(); err != nil {
			valid = false
		}
	}
	if v.Selection != nil {
		if v.Policy == nil || v.Selection.PolicyID != v.Policy.ID {
			valid = false
		} else if !ValidSourceSelection(*v.Selection) {
			valid = false
		}
	}
	return action, id, valid && count == 1
}

// CreateConfiguration reauthenticates and commits object + audit atomically.
// Reusing an ID is a conflict, never an overwrite or duplicate plan.
func (s *Store) CreateConfiguration(ctx context.Context, c VaultCaller, v Configuration) error {
	action, id, valid := v.object()
	if !valid {
		return errors.New("invalid configuration metadata")
	}
	return s.vaultOperationGuarded(ctx, c, action, id, func(ctx context.Context, tx *sql.Tx) error {
		var pending int
		if tx.QueryRowContext(ctx, "SELECT coalesce(max(recovery_pending),0) FROM vault_config").Scan(&pending) != nil || pending != 0 {
			return errVault
		}
		return nil
	}, func(ctx context.Context, tx *sql.Tx, p access.Principal) error {
		if !p.Allows(access.ManageConfiguration, access.Scope{}) {
			return errVault
		}
		switch {
		case v.Source != nil:
			return insertMetadataTx(ctx, tx, "sources", "INSERT INTO sources(id,kind) VALUES(?,?)", v.Source.ID, v.Source.Kind)
		case v.Target != nil:
			return insertMetadataTx(ctx, tx, "targets", "INSERT INTO targets(id,kind) VALUES(?,?)", v.Target.ID, v.Target.Kind)
		default:
			if err := insertMetadataTx(ctx, tx, "policies", "INSERT INTO policies(id,source_id,target_id) VALUES(?,?,?)", v.Policy.ID, v.Policy.SourceID, v.Policy.TargetID); err != nil {
				return err
			}
			if v.Schedule != nil {
				if err := insertScheduleTx(ctx, tx, *v.Schedule); err != nil {
					return err
				}
			}
			if v.Selection != nil {
				return insertSelectionTx(ctx, tx, *v.Selection)
			}
			return nil
		}
	})
}
