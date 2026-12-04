package sessionsync

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"al.essio.dev/pkg/shellescape"
)

//go:embed guest_scan.py
var guestScanScript string

const (
	maxFileBytes     = 64 << 20
	maxBatchReadOut  = 96 << 20
	maxManifestBytes = 16 << 20
	peekBytes        = 64 << 10
)

var tzShanghai = time.FixedZone("CST", 8*3600)

type FileEntry struct {
	ProjectDir  string `json:"project_dir"`
	RelPath     string `json:"rel_path"`
	SourcePath  string `json:"source_path"`
	Size        int64  `json:"size"`
	ModTimeUnix int64  `json:"mtime"`
	BirthUnix   int64  `json:"btime,omitempty"`
	CreatedDate string `json:"created_date,omitempty"`
}

type Source interface {
	List(ctx context.Context) ([]FileEntry, error)
	Read(ctx context.Context, entry FileEntry) ([]byte, error)
}

// BatchSource reads multiple files over a single underlying connection.
type BatchSource interface {
	ReadBatch(ctx context.Context, entries []FileEntry) ([][]byte, error)
}

// GuestCommandRunner matches workbench.Guest.Command so GuestSource works
// identically for both Local Lima VMs and SSH Cloud Docker containers.
type GuestCommandRunner interface {
	Command(ctx context.Context, remote string) *exec.Cmd
}

type GuestSource struct {
	runner GuestCommandRunner
}

func NewGuestSource(runner GuestCommandRunner) *GuestSource {
	return &GuestSource{runner: runner}
}

func (s *GuestSource) List(ctx context.Context) ([]FileEntry, error) {
	if s.runner == nil {
		return nil, errors.New("guest runner is not available")
	}
	cmd := s.runner.Command(ctx, "python3 -I - list")
	cmd.Stdin = strings.NewReader(guestScanScript)
	out, err := runBounded(cmd, maxManifestBytes)
	if err != nil {
		return nil, fmt.Errorf("list guest sessions: %w", err)
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}
	var entries []FileEntry
	if err := json.Unmarshal(out, &entries); err != nil {
		return nil, fmt.Errorf("decode guest session manifest: %w", err)
	}
	return entries, nil
}

func (s *GuestSource) Read(ctx context.Context, entry FileEntry) ([]byte, error) {
	if s.runner == nil {
		return nil, errors.New("guest runner is not available")
	}
	remote := "python3 -I - read " + shellescape.Quote(entry.SourcePath)
	cmd := s.runner.Command(ctx, remote)
	cmd.Stdin = strings.NewReader(guestScanScript)
	out, err := runBounded(cmd, maxFileBytes)
	if err != nil {
		return nil, fmt.Errorf("read guest session %s: %w", entry.RelPath, err)
	}
	return out, nil
}

// ReadBatch fetches a batch of guest session files over a single SSH command,
// avoiding opening dozens of short-lived SSH connections per sync cycle.
func (s *GuestSource) ReadBatch(ctx context.Context, entries []FileEntry) ([][]byte, error) {
	if s.runner == nil {
		return nil, errors.New("guest runner is not available")
	}
	if len(entries) == 0 {
		return nil, nil
	}
	paths := make([]string, len(entries))
	for i, e := range entries {
		paths[i] = e.SourcePath
	}
	rawJSON, err := json.Marshal(paths)
	if err != nil {
		return nil, err
	}
	encoded := base64.StdEncoding.EncodeToString(rawJSON)
	remote := "python3 -I - read-batch " + shellescape.Quote(encoded)
	cmd := s.runner.Command(ctx, remote)
	cmd.Stdin = strings.NewReader(guestScanScript)
	out, err := runBounded(cmd, maxBatchReadOut)
	if err != nil {
		return nil, fmt.Errorf("batch read %d guest sessions: %w", len(entries), err)
	}
	reader := bufio.NewReader(bytes.NewReader(out))
	results := make([][]byte, len(entries))
	for i, e := range entries {
		header, err := reader.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("batch read header for %s: %w", e.RelPath, err)
		}
		header = strings.TrimRight(header, "\r\n")
		if strings.HasPrefix(header, "ERR ") {
			return nil, fmt.Errorf("read guest session %s: %s", e.RelPath, strings.TrimPrefix(header, "ERR "))
		}
		if !strings.HasPrefix(header, "OK ") {
			return nil, fmt.Errorf("unexpected batch header for %s: %q", e.RelPath, header)
		}
		n, err := strconv.Atoi(strings.TrimPrefix(header, "OK "))
		if err != nil || n < 0 || int64(n) > maxFileBytes {
			return nil, fmt.Errorf("invalid batch length for %s: %q", e.RelPath, header)
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(reader, buf); err != nil {
			return nil, fmt.Errorf("batch read body for %s: %w", e.RelPath, err)
		}
		results[i] = buf
	}
	return results, nil
}
func runBounded(cmd *exec.Cmd, limit int64) ([]byte, error) {
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	data, readErr := io.ReadAll(io.LimitReader(stdout, limit+1))
	waitErr := cmd.Wait()
	if readErr != nil {
		return nil, readErr
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("output exceeded %d bytes", limit)
	}
	if waitErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, fmt.Errorf("%w: %s", waitErr, msg)
		}
		return nil, waitErr
	}
	return data, nil
}

// LocalSource scans a local Claude Code projects directory (e.g. ~/.claude/projects).
type LocalSource struct {
	projectsDir string
}

func NewLocalSource(projectsDir string) *LocalSource {
	return &LocalSource{projectsDir: projectsDir}
}

func (s *LocalSource) List(_ context.Context) ([]FileEntry, error) {
	info, err := os.Lstat(s.projectsDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("invalid projects directory %s", s.projectsDir)
	}

	projDirs, err := os.ReadDir(s.projectsDir)
	if err != nil {
		return nil, err
	}
	var entries []FileEntry
	for _, pd := range projDirs {
		if !pd.IsDir() || pd.Type()&os.ModeSymlink != 0 {
			continue
		}
		projName := pd.Name()
		projRoot := filepath.Join(s.projectsDir, projName)
		err := filepath.WalkDir(projRoot, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			name := d.Name()
			if strings.HasSuffix(name, ".tmp") || strings.Contains(name, ".orphaned-") {
				return nil
			}
			fi, err := os.Lstat(p)
			if err != nil || !fi.Mode().IsRegular() || fi.Size() <= 0 || fi.Size() > maxFileBytes {
				return nil
			}
			rel, err := filepath.Rel(projRoot, p)
			if err != nil {
				return nil
			}
			rel = filepath.ToSlash(rel)
			entries = append(entries, FileEntry{
				ProjectDir:  projName,
				RelPath:     rel,
				SourcePath:  p,
				Size:        fi.Size(),
				ModTimeUnix: fi.ModTime().Unix(),
			})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return entries, nil
}

func (s *LocalSource) Read(_ context.Context, entry FileEntry) ([]byte, error) {
	fi, err := os.Lstat(entry.SourcePath)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxFileBytes {
		return nil, fmt.Errorf("invalid session file %s", entry.RelPath)
	}
	return os.ReadFile(entry.SourcePath)
}

func createdDateFromBytes(entry FileEntry, raw []byte) string {
	if entry.CreatedDate != "" {
		return entry.CreatedDate
	}
	if strings.HasSuffix(entry.RelPath, ".jsonl") {
		limit := len(raw)
		if limit > peekBytes {
			limit = peekBytes
		}
		scanner := bufio.NewScanner(bytes.NewReader(raw[:limit]))
		scanner.Buffer(make([]byte, 4096), peekBytes)
		for scanner.Scan() {
			line := bytes.TrimSpace(scanner.Bytes())
			if len(line) == 0 {
				continue
			}
			var row struct {
				Timestamp string `json:"timestamp"`
			}
			if json.Unmarshal(line, &row) == nil && row.Timestamp != "" {
				if parsed, err := time.Parse(time.RFC3339Nano, row.Timestamp); err == nil {
					return parsed.In(tzShanghai).Format("2006-01-02")
				}
			}
		}
	}
	ts := entry.BirthUnix
	if ts <= 0 {
		ts = entry.ModTimeUnix
	}
	return time.Unix(ts, 0).In(tzShanghai).Format("2006-01-02")
}
