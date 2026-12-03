package dashboard

import "github.com/henriquezani/factory/internal/launch"

// The dashboard's actions are factory commands started by internal/launch.
type (
	Job       = launch.Job
	Launcher  = launch.Launcher
	Processes = launch.Processes
)
