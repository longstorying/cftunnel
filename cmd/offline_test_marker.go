//go:build cftunnel_test_api

package cmd

import "github.com/spf13/cobra"

func init() {
	rootCmd.AddCommand(&cobra.Command{Use: "offline-test-build", Hidden: true, Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {}})
}
