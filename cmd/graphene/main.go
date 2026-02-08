package main

import (
	"fmt"
	"os"

	"github.com/graphene-sh/cli/internal/commands"
)

func main() {
	out, err := commands.Execute(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		fmt.Fprintln(os.Stderr, out)
		os.Exit(1)
	}
	fmt.Println(out)
}
