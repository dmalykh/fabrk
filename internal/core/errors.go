package core

import "errors"

var (
	ErrLocked         = errors.New("the item is locked by another run")
	ErrItemTooLarge   = errors.New("the item is too large for an environment variable")
	ErrRunNotFound    = errors.New("run not found")
	ErrStateDamaged   = errors.New("the saved state cannot be read")
	ErrUnsafeValue    = errors.New("the value has characters that are not allowed in a command")
	ErrAlreadyRunning = errors.New("fabrk is already running here")
	ErrTaskNotFound   = errors.New("task not found")
	ErrEmptyTask      = errors.New("the task has no text")
	ErrNoQuestion     = errors.New("no open question has this id")
	ErrEmptyAnswer    = errors.New("the answer has no text")
	ErrNoProject      = errors.New("no .hcl files in the directory")
)
