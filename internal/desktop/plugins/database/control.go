package database

import (
	"context"
	"errors"

	data "larik/internal/desktop/plugins/database/data"
)

type ControlRequest struct {
	Action, Profile, Schema, Table, SQL string
	Limit                               int
}

// Control runs a Database action after the host has authorized the caller.
// The manager still enforces each profile's agent-access setting.
func Control(manager *data.Manager, request ControlRequest) (any, error) {
	if manager == nil {
		return nil, errors.New("database service unavailable")
	}
	limit := BoundedRows(request.Limit)
	switch request.Action {
	case "profiles":
		return manager.List(true), nil
	case "schema":
		return manager.Schema(context.Background(), request.Profile, true)
	case "rows":
		return manager.Rows(context.Background(), request.Profile, request.Schema, request.Table, 0, limit, true)
	case "query":
		return manager.Query(context.Background(), request.Profile, request.SQL, limit, true)
	default:
		return nil, errors.New("unknown Database action")
	}
}

func BoundedRows(limit int) int {
	if limit <= 0 || limit > data.MaxRows {
		return data.DefaultRows
	}
	return limit
}
