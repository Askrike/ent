package cli

import "github.com/spf13/cobra"

func addCommands(root *cobra.Command) {
	for _, c := range sandboxCommands() {
		root.AddCommand(c)
	}
	for _, c := range shareCommands() {
		root.AddCommand(c)
	}
	for _, c := range accessCommands() {
		root.AddCommand(c)
	}
	for _, c := range adminCommands() {
		root.AddCommand(c)
	}
	for _, c := range agentCommands() {
		root.AddCommand(c)
	}
	root.AddCommand(serverCmd(), releaseCmd())
}
