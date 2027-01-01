package api

// ProcSample is one telemetry point of a unit's cgroup or a process tree (procmon.Sample).
type ProcSample struct {
	At           int64   `json:"at"`
	CPUPercent   float64 `json:"cpuPercent"`
	MemBytes     uint64  `json:"memBytes"`
	ReadBPS      uint64  `json:"readBps"`
	WriteBPS     uint64  `json:"writeBps"`
	PhysReadBPS  uint64  `json:"physReadBps,omitempty"`
	PhysWriteBPS uint64  `json:"physWriteBps,omitempty"`
	Procs        int     `json:"procs"`
}

// ProcHost is the whole machine's use (procmon.Host); one saturated CPU is 100%, as in ProcSample.
type ProcHost struct {
	CPUPercent float64 `json:"cpuPercent"`
	Cores      int     `json:"cores"`
	MemBytes   uint64  `json:"memBytes"`
	MemTotal   uint64  `json:"memTotal"`
}

// ProcChannel links a running agent process to one of its channels by reverse lookup.
type ProcChannel struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Archived bool   `json:"archived,omitempty"`
}

// ManagedProc is one entry in GET /v1/internal/procs (a managed service, hosted agent, or tunnel).
type ManagedProc struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Owner           string            `json:"owner,omitempty"`
	OwnerName       string            `json:"ownerName,omitempty"`
	CanManage       bool              `json:"canManage"`
	Kind            string            `json:"kind"`  // "self" | "service" | "agent" | "tunnel"
	State           string            `json:"state"` // "running" | "starting" | "stopped" | "failed"
	Unit            string            `json:"unit,omitempty"`
	Dir             string            `json:"dir,omitempty"`
	Version         string            `json:"version,omitempty"`
	Argv            []string          `json:"argv,omitempty"`
	Cwd             string            `json:"cwd,omitempty"`
	Env             map[string]string `json:"env,omitempty"`
	Secrets         []string          `json:"secrets,omitempty"`
	Mode            string            `json:"mode,omitempty"`        // "service" | "console"
	Health          string            `json:"health,omitempty"`      // "" | "port" | "http:/path"
	HealthState     string            `json:"healthState,omitempty"` // "" | "healthy" | "unhealthy"
	StopCmd         string            `json:"stopCmd,omitempty"`
	Restart         string            `json:"restart,omitempty"` // "no" | "on-failure" | "always"
	Persistent      bool              `json:"persistent,omitempty"` // true: kept across one-click cleanup
	Port            int               `json:"port,omitempty"`
	Web             bool              `json:"web,omitempty"` // the port answers / with a page
	RestartRequired bool              `json:"restartRequired,omitempty"`
	StartTimeout    int               `json:"startTimeout,omitempty"` // seconds a start may take; 0: 120
	LastError       string            `json:"lastError,omitempty"`    // why its last change was taken back, and it runs as before
	Ready           *bool             `json:"ready,omitempty"`
	StartupLogs     string            `json:"startupLogs,omitempty"`
	PID             int               `json:"pid,omitempty"`
	ExitCode        *int              `json:"exitCode,omitempty"`
	Signal          string            `json:"signal,omitempty"`
	StartedAt       int64             `json:"startedAt,omitempty"`
	UpdatedAt       int64             `json:"updatedAt,omitempty"`
	Session         string            `json:"session,omitempty"`
	Agent           string            `json:"agent,omitempty"`
	Busy            bool              `json:"busy,omitempty"`
	Channels        []ProcChannel     `json:"channels,omitempty"`
	Latest          ProcSample        `json:"latest"`
	History         []ProcSample      `json:"history,omitempty"`
}

// ProcsSnapshot is the reply of GET /v1/internal/procs.
type ProcsSnapshot struct {
	At      int64         `json:"at"`
	Total   ProcSample    `json:"total"`
	Host    *ProcHost     `json:"host,omitempty"`
	History []ProcSample  `json:"history,omitempty"`
	Procs   []ManagedProc `json:"procs"`
}

// ProcMount optionally mounts a newly created service as a channel/guild interactive web page.
type ProcMount struct {
	Channel string `json:"channel,omitempty"`
	Guild   string `json:"guild,omitempty"`
	Title   string `json:"title,omitempty"`
	Access  string `json:"access,omitempty"`
}

// ProcSpec is the body of POST /v1/internal/procs.
type ProcSpec struct {
	ID      string            `json:"id,omitempty"`
	Name    string            `json:"name"`
	Argv    []string          `json:"argv"`
	Cwd     string            `json:"cwd,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Secrets []string          `json:"secrets,omitempty"`
	Mode    string            `json:"mode,omitempty"`   // "service" | "console"
	Health  string            `json:"health,omitempty"` // "" | "port" | "http:/path"
	StopCmd string            `json:"stop_cmd,omitempty"`
	Restart    string            `json:"restart,omitempty"` // "no" | "on-failure" | "always"
	Persistent *bool             `json:"persistent,omitempty"` // false (default): temporary; true: persistent
	Port       int               `json:"port,omitempty"`
	Start   *bool             `json:"start,omitempty"`
	// StartTimeout is how many seconds a start may take before its health check counts.
	StartTimeout int        `json:"start_timeout,omitempty"`
	WaitReady    bool       `json:"wait_ready,omitempty"`
	Mount        *ProcMount `json:"mount,omitempty"`
	Confirm      string     `json:"confirm,omitempty"`
}

// ProcPatch is the body of PATCH /v1/internal/procs/{id}.
type ProcPatch struct {
	Name    *string           `json:"name,omitempty"`
	Argv    *[]string         `json:"argv,omitempty"`
	Cwd     *string           `json:"cwd,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Secrets *[]string         `json:"secrets,omitempty"`
	Mode    *string           `json:"mode,omitempty"`
	Health  *string           `json:"health,omitempty"`
	StopCmd *string           `json:"stop_cmd,omitempty"`
	Restart    *string           `json:"restart,omitempty"`
	Persistent *bool             `json:"persistent,omitempty"`
	Port       *int              `json:"port,omitempty"`

	StartTimeout *int `json:"start_timeout,omitempty"`

	Confirm string `json:"confirm,omitempty"`
}

// ProcStdin is the body of POST /v1/internal/procs/{id}/stdin.
type ProcStdin struct {
	Text string `json:"text"`
}

// ProcDetectReq is the body of POST /v1/internal/procs/detect.
type ProcDetectReq struct {
	Cwd string `json:"cwd"`
}

// ProcDetectedStart is one suggested startup command discovered from a directory.
type ProcDetectedStart struct {
	Name    string   `json:"name"`
	Label   string   `json:"label"`
	Argv    []string `json:"argv"`
	Mode    string   `json:"mode"`
	Port    int      `json:"port,omitempty"`
	Health  string   `json:"health,omitempty"`
	StopCmd string   `json:"stop_cmd,omitempty"`
	Source  string   `json:"source"`
}

// ProcDetectReply is the response of POST /v1/internal/procs/detect.
type ProcDetectReply struct {
	Items []ProcDetectedStart `json:"items"`
}

// ProcLogs is the reply of GET /v1/internal/procs/{id}/logs.
type ProcLogs struct {
	Out string `json:"out"`
	Err string `json:"err"`
	Dir string `json:"dir,omitempty"`
}

// ClearAgentsRequest is the body of POST /v1/internal/procs/clear-agents.
type ClearAgentsRequest struct {
	All bool `json:"all,omitempty"` // false: idle running agents only; true: all running agents
}

// ClearAgentsReply is the reply of POST /v1/internal/procs/clear-agents.
type ClearAgentsReply struct {
	OK      bool `json:"ok"`
	Stopped int  `json:"stopped"`
}

// ClearServicesReply is the reply of POST /v1/internal/procs/clear-services.
type ClearServicesReply struct {
	OK      bool `json:"ok"`
	Removed int  `json:"removed"`
}
