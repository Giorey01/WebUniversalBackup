package service

import (
	"context"
	"errors"

	"github.com/giorey01/webuniversalbackup/internal/auth"
	"github.com/giorey01/webuniversalbackup/internal/domain"
)

var errAdminOnly = domain.Forbidden("forbidden", "Only administrators can do this.")

func requireAdmin(p domain.Principal) error {
	if !p.User.IsAdmin {
		return errAdminOnly
	}
	return nil
}

func (a *Accounts) ListUsers(ctx context.Context, actor domain.Principal) ([]domain.User, error) {
	if err := requireAdmin(actor); err != nil {
		return nil, err
	}
	return a.users.ListUsers(ctx)
}

type CreateUserInput struct {
	Email    string
	Password string
	IsAdmin  bool
}

// CreateUser adds an account. actor must be an administrator; pass nil only from
// trusted entry points such as the create-admin command.
func (a *Accounts) CreateUser(ctx context.Context, actor *domain.Principal, in CreateUserInput) (domain.User, error) {
	if actor != nil {
		if err := requireAdmin(*actor); err != nil {
			return domain.User{}, err
		}
	}
	email, err := domain.NormalizeEmail(in.Email)
	if err != nil {
		return domain.User{}, domain.Invalid("invalid_request", "Enter a valid email address, such as name@example.com.")
	}
	if err := domain.ValidatePassword(in.Password); err != nil {
		return domain.User{}, err
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		return domain.User{}, err
	}
	u, err := a.users.CreateUser(ctx, email, hash, in.IsAdmin)
	if errors.Is(err, domain.ErrConflict) {
		return domain.User{}, domain.Conflict("email_taken", "A user with this email already exists.")
	}
	if err != nil {
		return domain.User{}, err
	}
	by := "cli"
	if actor != nil {
		by = actor.User.ID
	}
	a.log.Info("user created", "user_id", u.ID, "by", by)
	return u, nil
}

// UpdateUserInput changes only the fields that are not nil.
type UpdateUserInput struct {
	IsAdmin  *bool
	Disabled *bool
	Password *string
	// ResetTOTP turns off the user's two-factor authentication, for a lost phone.
	ResetTOTP bool
}

var errSelfLockout = domain.Conflict("self_lockout",
	"You cannot remove your own administrator role, disable or delete yourself. Ask another administrator.")

// UpdateUser changes another user's role, status or password. Setting a password
// or disabling the user ends their sessions.
func (a *Accounts) UpdateUser(ctx context.Context, actor domain.Principal, id string, in UpdateUserInput) (domain.User, error) {
	if err := requireAdmin(actor); err != nil {
		return domain.User{}, err
	}
	if _, err := a.users.UserByID(ctx, id); errors.Is(err, domain.ErrNotFound) {
		return domain.User{}, domain.NotFound("There is no user with this id.")
	} else if err != nil {
		return domain.User{}, err
	}
	disabling := in.Disabled != nil && *in.Disabled
	if id == actor.User.ID && ((in.IsAdmin != nil && !*in.IsAdmin) || disabling) {
		return domain.User{}, errSelfLockout
	}
	var hash string
	if in.Password != nil {
		if err := domain.ValidatePassword(*in.Password); err != nil {
			return domain.User{}, err
		}
		var err error
		if hash, err = auth.HashPassword(*in.Password); err != nil {
			return domain.User{}, err
		}
	}

	if in.IsAdmin != nil {
		if err := a.users.SetAdmin(ctx, id, *in.IsAdmin); err != nil {
			return domain.User{}, err
		}
	}
	if in.Disabled != nil {
		if err := a.users.SetDisabled(ctx, id, *in.Disabled); err != nil {
			return domain.User{}, err
		}
	}
	if hash != "" {
		if err := a.users.SetPassword(ctx, id, hash); err != nil {
			return domain.User{}, err
		}
	}
	if in.ResetTOTP && a.mfa != nil {
		if err := a.mfa.DisableTOTP(ctx, id); err != nil {
			return domain.User{}, err
		}
		a.log.Info("two-factor authentication reset", "user_id", id, "by", actor.User.ID)
	}
	if hash != "" || disabling {
		keep := ""
		if id == actor.User.ID {
			keep = actor.Credential.ID
		}
		if err := a.creds.DeleteSessions(ctx, id, keep); err != nil {
			return domain.User{}, err
		}
	}
	a.log.Info("user updated", "user_id", id, "by", actor.User.ID)
	return a.users.UserByID(ctx, id)
}

// DeleteUser removes a user, their credentials, jobs and stored data.
func (a *Accounts) DeleteUser(ctx context.Context, actor domain.Principal, id string) error {
	if err := requireAdmin(actor); err != nil {
		return err
	}
	if id == actor.User.ID {
		return errSelfLockout
	}
	if err := a.users.DeleteUser(ctx, id); errors.Is(err, domain.ErrNotFound) {
		return domain.NotFound("There is no user with this id.")
	} else if err != nil {
		return err
	}
	a.log.Info("user deleted", "user_id", id, "by", actor.User.ID)
	// The account is gone already; leftover files are logged, not returned, so the
	// admin is not told the deletion failed when it did not.
	for _, r := range a.removers {
		if err := r.RemoveUserData(ctx, id); err != nil {
			a.log.Error("remove user data", "user_id", id, "err", err)
		}
	}
	return nil
}
