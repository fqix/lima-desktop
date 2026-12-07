// Package lima wraps the limactl command line. It is the only way this app reaches Lima.
package lima

import "time"

// Instance states; the values are those of the status field of `limactl list --format json`.
const (
	StatusRunning = "Running"
	StatusStopped = "Stopped"
	StatusBroken  = "Broken"
)

// Instance is the subset of one line of `limactl list --format json` that the UI needs. config
// and param are left out on purpose: the first is large, the second may hold sensitive values
// such as tokens.
type Instance struct {
	Name          string   `json:"name"`
	Hostname      string   `json:"hostname"`
	Status        string   `json:"status"`
	Dir           string   `json:"dir"`
	VMType        string   `json:"vmType"`
	Arch          string   `json:"arch"`
	CPUs          int      `json:"cpus"`
	Memory        int64    `json:"memory"`
	Disk          int64    `json:"disk"`
	SSHLocalPort  int      `json:"sshLocalPort"`
	SSHAddress    string   `json:"sshAddress"`
	SSHConfigFile string   `json:"sshConfigFile"`
	Protected     bool     `json:"protected"`
	LimaVersion   string   `json:"limaVersion"`
	Errors        []string `json:"errors"`
}

// Event is one line printed by `limactl watch --json`.
type Event struct {
	Instance string       `json:"instance"`
	Event    EventPayload `json:"event"`
}

// EventPayload is the body of an event sent by the hostagent.
type EventPayload struct {
	Time   time.Time   `json:"time"`
	Status EventStatus `json:"status"`
}

// EventStatus declares only the fields the UI uses; the others (portForward, vsock and so on)
// are ignored when parsing.
type EventStatus struct {
	Running             bool                 `json:"running"`
	Degraded            bool                 `json:"degraded"`
	Exiting             bool                 `json:"exiting"`
	Errors              []string             `json:"errors"`
	SSHLocalPort        int                  `json:"sshLocalPort"`
	RequirementProgress *RequirementProgress `json:"requirementProgress"`
}

// RequirementProgress describes how check Step of Total is going during a start.
type RequirementProgress struct {
	Step        int    `json:"step"`
	Total       int    `json:"total"`
	Description string `json:"description"`
	Done        bool   `json:"done"`
}
