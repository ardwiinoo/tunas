package main

import (
	"bufio"
	"os"
)

func newScanner() *bufio.Scanner { return bufio.NewScanner(os.Stdin) }
