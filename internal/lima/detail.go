package lima

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// 日志文件名形如 ha.stderr.log、serialv.log；不允许带路径分隔符。
var logFileRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*\.log$`)

// DetailMount 是实例配置里的一个挂载。
type DetailMount struct {
	Location   string `json:"location"`
	MountPoint string `json:"mountPoint"`
	Writable   bool   `json:"writable"`
}

// PortForward 是实例配置里的一条端口转发规则。
type PortForward struct {
	Proto          string `json:"proto"`
	GuestIP        string `json:"guestIP"`
	GuestPort      int    `json:"guestPort"`
	GuestPortRange [2]int `json:"guestPortRange"`
	GuestSocket    string `json:"guestSocket"`
	HostIP         string `json:"hostIP"`
	HostPort       int    `json:"hostPort"`
	HostPortRange  [2]int `json:"hostPortRange"`
	HostSocket     string `json:"hostSocket"`
	// Ignore 为 true 表示匹配到的端口不转发。
	Ignore bool `json:"ignore"`
}

// DetailNetwork 是实例接入的一个网络。
type DetailNetwork struct {
	Lima       string `json:"lima"`
	Socket     string `json:"socket"`
	VZNAT      bool   `json:"vzNAT"`
	Interface  string `json:"interface"`
	MacAddress string `json:"macAddress"`
}

// InstanceDetail 是详情页展示的实例信息，比列表里的 Instance 多出配置相关的内容。
type InstanceDetail struct {
	Instance
	// Message 是模板给用户的使用提示，例如怎样拿到 kubeconfig。
	Message         string          `json:"message"`
	HostAgentPID    int             `json:"hostAgentPID"`
	DriverPID       int             `json:"driverPID"`
	OS              string          `json:"os"`
	MountType       string          `json:"mountType"`
	GuestUser       string          `json:"guestUser"`
	GuestHome       string          `json:"guestHome"`
	Mounts          []DetailMount   `json:"mounts"`
	PortForwards    []PortForward   `json:"portForwards"`
	Networks        []DetailNetwork `json:"networks"`
	AdditionalDisks []string        `json:"additionalDisks"`
}

// LogFile 是实例目录下的一个日志文件。
type LogFile struct {
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// LogChunk 是从日志文件里读出的一段。
type LogChunk struct {
	Data string `json:"data"`
	// Offset 是下一次读取应该传入的位置。
	Offset int64 `json:"offset"`
	Size   int64 `json:"size"`
	// Reset 为 true 表示文件被截断或重建过，调用方应该清空已显示的内容。
	Reset bool `json:"reset"`
}

// Detail 返回单个实例的详细信息。
func (c *Client) Detail(ctx context.Context, name string) (InstanceDetail, error) {
	if err := ValidateName(name); err != nil {
		return InstanceDetail{}, err
	}
	out, err := c.run(ctx, "list", "--format", "json", name)
	if err != nil {
		return InstanceDetail{}, err
	}
	detail, err := parseDetail(out)
	if err != nil {
		return InstanceDetail{}, fmt.Errorf("limactl list %s: %w", name, err)
	}
	return detail, nil
}

func parseDetail(data []byte) (InstanceDetail, error) {
	var raw struct {
		Instance
		Message      string `json:"message"`
		HostAgentPID int    `json:"hostAgentPID"`
		DriverPID    int    `json:"driverPID"`
		Config       struct {
			OS        string `json:"os"`
			MountType string `json:"mountType"`
			User      struct {
				Name string `json:"name"`
				Home string `json:"home"`
			} `json:"user"`
			Mounts          []DetailMount     `json:"mounts"`
			PortForwards    []PortForward     `json:"portForwards"`
			Networks        []DetailNetwork   `json:"networks"`
			AdditionalDisks []json.RawMessage `json:"additionalDisks"`
		} `json:"config"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&raw); err != nil {
		if errors.Is(err, io.EOF) {
			return InstanceDetail{}, errors.New("instance not found")
		}
		return InstanceDetail{}, fmt.Errorf("decode instance: %w", err)
	}

	detail := InstanceDetail{
		Instance:        raw.Instance,
		Message:         strings.TrimSpace(raw.Message),
		HostAgentPID:    raw.HostAgentPID,
		DriverPID:       raw.DriverPID,
		OS:              raw.Config.OS,
		MountType:       raw.Config.MountType,
		GuestUser:       raw.Config.User.Name,
		GuestHome:       raw.Config.User.Home,
		Mounts:          raw.Config.Mounts,
		PortForwards:    raw.Config.PortForwards,
		Networks:        raw.Config.Networks,
		AdditionalDisks: []string{},
	}
	if detail.Mounts == nil {
		detail.Mounts = []DetailMount{}
	}
	if detail.PortForwards == nil {
		detail.PortForwards = []PortForward{}
	}
	if detail.Networks == nil {
		detail.Networks = []DetailNetwork{}
	}
	for i := range detail.Mounts {
		// 没写挂载点时，虚拟机里的路径与宿主机相同。
		if detail.Mounts[i].MountPoint == "" {
			detail.Mounts[i].MountPoint = detail.Mounts[i].Location
		}
	}
	for _, item := range raw.Config.AdditionalDisks {
		// 磁盘既可以只写名字，也可以写成带 name 字段的对象。
		var name string
		if err := json.Unmarshal(item, &name); err != nil {
			var object struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal(item, &object); err != nil {
				continue
			}
			name = object.Name
		}
		if name != "" {
			detail.AdditionalDisks = append(detail.AdditionalDisks, name)
		}
	}
	return detail, nil
}

// trimPartialRune 去掉末尾不完整的 UTF-8 字符（最多 3 个字节）。
// 只处理"还没写完"的情况：本身就不合法的字节序列原样保留，不然读取位置会永远停在那里。
func trimPartialRune(buf []byte) []byte {
	for i := 1; i <= utf8.UTFMax && i <= len(buf); i++ {
		tail := buf[len(buf)-i:]
		if utf8.RuneStart(tail[0]) {
			if utf8.FullRune(tail) {
				return buf
			}
			return buf[:len(buf)-i]
		}
	}
	return buf
}

// ReadConfig 返回实例目录里 lima.yaml 的内容。
func ReadConfig(dir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, "lima.yaml"))
	if err != nil {
		return "", fmt.Errorf("read instance config: %w", err)
	}
	return string(data), nil
}

// ListLogs 列出实例目录下的日志文件，按名称排序。
func ListLogs(dir string) ([]LogFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("list logs: %w", err)
	}
	logs := []LogFile{}
	for _, entry := range entries {
		if entry.IsDir() || !logFileRE.MatchString(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		logs = append(logs, LogFile{Name: entry.Name(), Size: info.Size(), Modified: info.ModTime()})
	}
	sort.Slice(logs, func(i, j int) bool { return logs[i].Name < logs[j].Name })
	return logs, nil
}

// ReadLog 从实例目录下的日志文件里读取一段，用于在界面上持续追踪日志。
//
// offset 为负数表示从文件末尾往前 maxBytes 处开始（首次打开时用）；
// 之后每次传入上一次返回的 Offset，就能读到新增的内容。
func ReadLog(dir, file string, offset int64, maxBytes int) (LogChunk, error) {
	if !logFileRE.MatchString(file) {
		return LogChunk{}, fmt.Errorf("invalid log file name %q", file)
	}
	if maxBytes <= 0 {
		return LogChunk{}, errors.New("maxBytes must be positive")
	}

	f, err := os.Open(filepath.Join(dir, file))
	if err != nil {
		return LogChunk{}, fmt.Errorf("open log: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return LogChunk{}, fmt.Errorf("stat log: %w", err)
	}
	size := info.Size()

	chunk := LogChunk{Size: size}
	start := offset
	skipPartialLine := false
	switch {
	case offset < 0:
		start = max(0, size-int64(maxBytes))
		// 从中间开始读时，第一行多半是不完整的，丢掉它。
		skipPartialLine = start > 0
	case offset > size:
		// 文件比上次读到的位置还短，说明被截断或重建了（例如实例重启）。
		start = 0
		chunk.Reset = true
	}

	buf := make([]byte, min(int64(maxBytes), size-start))
	n, err := f.ReadAt(buf, start)
	if err != nil && !errors.Is(err, io.EOF) {
		return LogChunk{}, fmt.Errorf("read log: %w", err)
	}
	// 块的末尾可能落在一个多字节字符中间，把不完整的那几个字节留给下一次读取。
	buf = trimPartialRune(buf[:n])
	chunk.Offset = start + int64(len(buf))

	if skipPartialLine {
		if i := bytes.IndexByte(buf, '\n'); i >= 0 {
			buf = buf[i+1:]
		}
	}
	chunk.Data = string(buf)
	return chunk, nil
}
