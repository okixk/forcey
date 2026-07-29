package protocol

// Status is the small file-based protocol shared by forcey.exe and forcey-gui.exe.
// The GUI intentionally treats the file as eventually consistent and retries if it
// catches a write in progress.
type Status struct {
	State                 string            `json:"state"`
	Stage                 int               `json:"stage,omitempty"`
	StageName             string            `json:"stageName,omitempty"`
	Message               string            `json:"message,omitempty"`
	CurrentPath           string            `json:"currentPath,omitempty"`
	CompletedItems        int64             `json:"completedItems,omitempty"`
	TotalItems            int64             `json:"totalItems,omitempty"`
	CompletedBytes        int64             `json:"completedBytes,omitempty"`
	TotalBytes            int64             `json:"totalBytes,omitempty"`
	ElapsedSeconds        float64           `json:"elapsedSeconds,omitempty"`
	ETASeconds            int64             `json:"etaSeconds,omitempty"`
	Directories           int64             `json:"directories,omitempty"`
	CancellationRequested bool              `json:"cancellationRequested,omitempty"`
	EstimatedProgress     bool              `json:"estimatedProgress,omitempty"`
	Stalled               bool              `json:"stalled,omitempty"`
	PromptID              string            `json:"promptId,omitempty"`
	Blockers              []BlockingProcess `json:"blockers,omitempty"`
	Protected             []BlockingProcess `json:"protected,omitempty"`
	Error                 string            `json:"error,omitempty"`
	ExitCode              int               `json:"exitCode,omitempty"`
}

type BlockingProcess struct {
	Name   string   `json:"name"`
	PID    int      `json:"pid"`
	Path   string   `json:"path,omitempty"`
	Files  []string `json:"files,omitempty"`
	Reason string   `json:"reason,omitempty"`
}

type Decision struct {
	PromptID  string `json:"promptId"`
	Terminate bool   `json:"terminate"`
}
