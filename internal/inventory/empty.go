package inventory

import "context"

// Empty is the Provider of a real machine without an array: nothing yet.
type Empty struct{}

func (Empty) Shares(context.Context) ([]Share, error)               { return []Share{}, nil }
func (Empty) Apps(context.Context) ([]App, error)                   { return []App{}, nil }
func (Empty) SetAppRunning(context.Context, string, bool) error     { return ErrNotFound }
func (Empty) VMs(context.Context) ([]VM, error)                     { return []VM{}, nil }
func (Empty) Interfaces(context.Context) ([]NetInterface, error)    { return []NetInterface{}, nil }
func (Empty) Notifications(context.Context) ([]Notification, error) { return []Notification{}, nil }
