package cmd

import (
	"io"
	"testing"

	"github.com/spf13/cobra"
)

// Exercise Cobra's flag parsing and validation without touching credentials,
// a local connector or a real Cloudflare account.
func TestUpModeFlags(t *testing.T) {
	for _, tc := range []struct {
		name   string
		args   []string
		detach bool
		route  string
		reject bool
	}{
		{name: "default foreground"},
		{name: "short background", args: []string{"-d"}, detach: true},
		{name: "long background", args: []string{"--detach"}, detach: true},
		{name: "single route", args: []string{"wiki"}, route: "wiki"},
		{name: "mixed name first", args: []string{"wiki", "-d"}, reject: true},
		{name: "mixed flag first", args: []string{"--detach", "wiki"}, reject: true},
		{name: "too many names", args: []string{"wiki", "site"}, reject: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newUpCommand()
			c.SetArgs(append([]string{}, tc.args...))
			c.SetOut(io.Discard)
			c.SetErr(io.Discard)
			ran := false
			c.RunE = func(cmd *cobra.Command, args []string) error {
				ran = true
				detach, err := cmd.Flags().GetBool("detach")
				if err != nil || detach != tc.detach {
					t.Fatalf("detach=%v err=%v; want %v", detach, err, tc.detach)
				}
				if tc.route == "" && len(args) != 0 || tc.route != "" && (len(args) != 1 || args[0] != tc.route) {
					t.Fatalf("unexpected route arguments: %v", args)
				}
				return nil
			}
			err := c.Execute()
			if (err != nil) != tc.reject || ran == tc.reject {
				t.Fatalf("unexpected dispatch: ran=%v err=%v", ran, err)
			}
		})
	}
}
