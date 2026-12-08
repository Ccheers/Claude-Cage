package sessionsync

import (
	"encoding/json"
	"errors"
	"os"
	"time"
)

type FileRecord struct {
	Size        int64     `json:"size"`
	ModTimeUnix int64     `json:"mtime"`
	SHA256      string    `json:"sha256"`
	CreatedDate string    `json:"created_date"`
	RelPath     string    `json:"rel_path,omitempty"`
	TOSKey      string    `json:"tos_key"`
	UploadedAt  time.Time `json:"uploaded_at"`
}

type SyncState struct {
	Version            int                   `json:"version"`
	LastRunAt          *time.Time            `json:"last_run_at,omitempty"`
	LastSuccessAt      *time.Time            `json:"last_success_at,omitempty"`
	LastError          string                `json:"last_error,omitempty"`
	LastScannedCount   int                   `json:"last_scanned_count"`
	LastUploadedCount  int                   `json:"last_uploaded_count"`
	TotalUploadedCount int64                 `json:"total_uploaded_count"`
	Files              map[string]FileRecord `json:"files"`
}

type StatusSummary struct {
	Running            bool       `json:"running"`
	LastRunAt          *time.Time `json:"last_run_at,omitempty"`
	LastSuccessAt      *time.Time `json:"last_success_at,omitempty"`
	LastError          string     `json:"last_error,omitempty"`
	LastScannedCount   int        `json:"last_scanned_count"`
	LastUploadedCount  int        `json:"last_uploaded_count"`
	TotalUploadedCount int64      `json:"total_uploaded_count"`
	TrackedFiles       int        `json:"tracked_files"`
}

func (s SyncState) Summary(running bool) StatusSummary {
	return StatusSummary{
		Running:            running,
		LastRunAt:          s.LastRunAt,
		LastSuccessAt:      s.LastSuccessAt,
		LastError:          s.LastError,
		LastScannedCount:   s.LastScannedCount,
		LastUploadedCount:  s.LastUploadedCount,
		TotalUploadedCount: s.TotalUploadedCount,
		TrackedFiles:       len(s.Files),
	}
}

func LoadState(profileDir string) SyncState {
	state := SyncState{Version: 1, Files: map[string]FileRecord{}}
	data, err := os.ReadFile(StatePath(profileDir))
	if err != nil {
		return state
	}
	var parsed SyncState
	if err := json.Unmarshal(data, &parsed); err != nil {
		return state
	}
	if parsed.Files == nil {
		parsed.Files = map[string]FileRecord{}
	}
	parsed.Version = 1
	return parsed
}

func SaveState(profileDir string, state SyncState) error {
	state.Version = 1
	if state.Files == nil {
		state.Files = map[string]FileRecord{}
	}
	if profileDir == "" {
		return errors.New("profile directory is empty")
	}
	return writePrivateJSON(StatePath(profileDir), state)
}
