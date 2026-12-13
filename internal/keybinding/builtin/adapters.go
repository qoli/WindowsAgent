// Package builtin is the composition point for trusted binding adapters.
package builtin

import (
	"flag"

	"github.com/qoli/WindowsAgent/internal/keybinding"
	"github.com/qoli/WindowsAgent/internal/keybinding/frontier"
)

type Options struct{ frontier frontier.Options }

func (o *Options) RegisterFlags(fs *flag.FlagSet, localAppData string) {
	o.frontier.RegisterFlags(fs, localAppData)
}

// Both offline inspection and the configured host use this list. Zero
// options allow inspection without selecting any filesystem roots.
func (o Options) Registry() (keybinding.Registry, error) {
	resolver, err := o.frontier.Resolver()
	if err != nil {
		return keybinding.Registry{}, err
	}
	return keybinding.New(resolver)
}
