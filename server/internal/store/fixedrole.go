package store

import (
	"context"
	"errors"

	"statesync/internal/engine"
)

// ErrRoleFixed is returned by SetRole when every user has the same role.
var ErrRoleFixed = errors.New("roles are fixed on this server")

// FixedRole wraps a store so every user has the same role, whatever is
// stored. The engine still enforces roles; this server just gives everyone
// one (the demo uses dispatcher, so every action is allowed).
func FixedRole(s Store, role engine.Role) Store { return fixedRole{s, role} }

type fixedRole struct {
	Store
	role engine.Role
}

func (f fixedRole) GetRole(context.Context, string) (engine.Role, error) { return f.role, nil }

func (f fixedRole) SetRole(context.Context, string, engine.Role) error { return ErrRoleFixed }
