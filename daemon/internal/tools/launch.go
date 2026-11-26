package tools

import "errors"

// ErrUnsafeBatchArgument indicates that a batch shim cannot carry an argument safely:
// cmd.exe would reinterpret it, so the command is refused instead of running with altered input.
var ErrUnsafeBatchArgument = errors.New("argument cannot pass through a batch shim unchanged")
