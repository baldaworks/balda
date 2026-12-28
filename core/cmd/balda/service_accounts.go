package main

import (
	"fmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/spf13/cobra"
)

func serviceAccountCommand() *cobra.Command {
	root := &cobra.Command{Use: "service-account", Short: "Manage named Core API service accounts"}
	var role string
	create := &cobra.Command{Use: "create NAME", Short: "Create a service account and print its token once", Args: cobra.ExactArgs(1), RunE: func(c *cobra.Command, args []string) error {
		runtime, err := openBackofficeMaintenance(c)
		if err != nil {
			return err
		}
		defer func() { _ = runtime.Close() }()
		token, err := runtime.CreateServiceAccount(c.Context(), args[0], usercmd.Role(role))
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(c.OutOrStdout(), token)
		return err
	}}
	create.Flags().StringVar(&role, "role", string(usercmd.RoleOperator), "operator or administrator")
	revoke := &cobra.Command{Use: "revoke NAME", Short: "Revoke a service account token", Args: cobra.ExactArgs(1), RunE: func(c *cobra.Command, args []string) error {
		runtime, err := openBackofficeMaintenance(c)
		if err != nil {
			return err
		}
		defer func() { _ = runtime.Close() }()
		return runtime.RevokeServiceAccount(c.Context(), args[0])
	}}
	root.AddCommand(create, revoke)
	return root
}
