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

// Log file names look like ha.stderr.log, serialv.log; path separators are not allowed.
var logFileRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*\.log$`)

// DetailMount is one mount in the configuration of an instance.
type DetailMount struct {
	Location   string `json:"location"`
	MountPoint string `json:"mountPoint"`
	Writable   bool   `json:"writable"`
}

// PortForward is one port forwarding rule in the configuration of an instance.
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
	// Ignore set to true means the matching ports are not forwarded.
	Ignore bool `json:"ignore"`
}

// DetailNetwork is one network the instance is attached to.
type DetailNetwork struct {
	Lima       string `json:"lima"`
	Socket     string `json:"socket"`
	VZNAT      bool   `json:"vzNAT"`
	Interface  string `json:"interface"`
	MacAddress string `json:"macAddress"`
}

// InstanceDetail is what the detail page shows about an instance: the Instance of the list
// plus what comes from the configuration.
type InstanceDetail struct {
	Instance
	// Message is the usage hint the template gives the user, for example how to get the
	// kubeconfig.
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

// LogFile is one log file in the instance directory.
type LogFile struct {
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// LogChunk is a piece read from a log file.
type LogChunk struct {
	Data string `json:"data"`
	// Offset is the position to pass to the next read.
	Offset int64 `json:"offset"`
	Size   int64 `json:"size"`
	// Reset set to true means the file was truncated or recreated; the caller should clear what it
	// has shown so far.
	Reset bool `json:"reset"`
}

// Detail returns the details of one instance.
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
		// Without a mount point, the path inside the VM is the same as on the host.
		if detail.Mounts[i].MountPoint == "" {
			detail.Mounts[i].MountPoint = detail.Mounts[i].Location
		}
	}
	for _, item := range raw.Config.AdditionalDisks {
		// A disk is written either as just a name or as an object with a name field.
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

// trimPartialRune drops an incomplete UTF-8 character (at most 3 bytes) from the end. It only
// handles "not fully written yet": a byte sequence that is invalid in itself is kept, or the
// read position would stay there forever.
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

// ReadConfig returns the content of lima.yaml in the instance directory.
func ReadConfig(dir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, "lima.yaml"))
	if err != nil {
		return "", fmt.Errorf("read instance config: %w", err)
	}
	return string(data), nil
}

// ListLogs lists the log files in the instance directory, sorted by name.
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

// ReadLog reads a piece of a log file in the instance directory; the UI uses it to follow a
// log.
//
// A negative offset means starting maxBytes before the end of the file (for the first read).
// After that, passing the Offset returned by the previous call gives what was added since.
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
		// When reading starts in the middle of the file the first line is most likely incomplete, so
		// it is dropped.
		skipPartialLine = start > 0
	case offset > size:
		// The file is shorter than the position of the last read: it was truncated or recreated (for
		// example when the instance restarted).
		start = 0
		chunk.Reset = true
	}

	buf := make([]byte, min(int64(maxBytes), size-start))
	n, err := f.ReadAt(buf, start)
	if err != nil && !errors.Is(err, io.EOF) {
		return LogChunk{}, fmt.Errorf("read log: %w", err)
	}
	// The chunk may end in the middle of a multi-byte character; the incomplete bytes are left for
	// the next read.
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
