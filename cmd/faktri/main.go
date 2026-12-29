package main

import (
	"fmt"
	"os"

	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
)

func main() {
	if err := newRootCmd().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(exitcode.Code(err))
	}
}
