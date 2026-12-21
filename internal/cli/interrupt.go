package cli

import (
	"context"
	"fmt"
	"os"
)

var interrupted <-chan struct{}

func readInterruptibly(read func() (string, error)) (string, error) {
	type answer struct {
		line string
		err  error
	}
	answered := make(chan answer, 1)
	go func() {
		line, err := read()
		answered <- answer{line, err}
	}()
	select {
	case a := <-answered:
		return a.line, a.err
	case <-interrupted:
		fmt.Fprintln(os.Stderr)
		return "", context.Canceled
	}
}
