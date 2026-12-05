// Package lima 封装 limactl 命令行，是本应用访问 Lima 的唯一入口。
package lima

import "time"

// 实例状态，取值与 `limactl list --format json` 的 status 字段一致。
const (
	StatusRunning = "Running"
	StatusStopped = "Stopped"
	StatusBroken  = "Broken"
)

// Instance 是 `limactl list --format json` 单行输出中界面需要的字段子集。
// 这里刻意不包含 config 和 param：前者体积大，后者可能带有令牌一类的敏感值。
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

// Event 是 `limactl watch --json` 输出的一行。
type Event struct {
	Instance string       `json:"instance"`
	Event    EventPayload `json:"event"`
}

// EventPayload 是 hostagent 发出的事件体。
type EventPayload struct {
	Time   time.Time   `json:"time"`
	Status EventStatus `json:"status"`
}

// EventStatus 只声明界面用得到的字段，其余字段（portForward、vsock 等）解析时忽略。
type EventStatus struct {
	Running             bool                 `json:"running"`
	Degraded            bool                 `json:"degraded"`
	Exiting             bool                 `json:"exiting"`
	Errors              []string             `json:"errors"`
	SSHLocalPort        int                  `json:"sshLocalPort"`
	RequirementProgress *RequirementProgress `json:"requirementProgress"`
}

// RequirementProgress 描述启动过程中第 Step/Total 项检查的进展。
type RequirementProgress struct {
	Step        int    `json:"step"`
	Total       int    `json:"total"`
	Description string `json:"description"`
	Done        bool   `json:"done"`
}
