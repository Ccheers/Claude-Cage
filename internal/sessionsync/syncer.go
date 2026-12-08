package sessionsync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strings"
	"sync"
	"time"
)

const presignBatchSize = 50
const readBatchFiles = 25
const readBatchMaxBytes = 32 << 20

type Result struct {
	Scanned  int `json:"scanned"`
	Uploaded int `json:"uploaded"`
	Skipped  int `json:"skipped"`
}

type Syncer struct {
	profileDir string
	source     Source
	client     *OpenAPIClient
	now        func() time.Time

	mu      sync.Mutex
	running bool
}

func NewSyncer(profileDir string, source Source, client *OpenAPIClient) *Syncer {
	if client == nil {
		client = NewOpenAPIClient(nil)
	}
	return &Syncer{
		profileDir: profileDir,
		source:     source,
		client:     client,
		now:        time.Now,
	}
}

func (s *Syncer) Status() StatusSummary {
	s.mu.Lock()
	running := s.running
	s.mu.Unlock()
	return LoadState(s.profileDir).Summary(running)
}

// SyncOnce performs one incremental sync pass. When force is false, recently
// modified files within CooldownSeconds are deferred to avoid uploading partial writes.
func (s *Syncer) SyncOnce(ctx context.Context, cfg Config, force bool) (Result, error) {
	normalized, err := cfg.NormalizeAndValidate()
	if err != nil {
		return Result{}, err
	}
	if !normalized.HasAuth(s.now()) {
		return Result{}, errors.New("尚未登录 JoyMaaS，无法同步会话")
	}
	// Auto-refresh JWT when within 7 days of expiry.
	if normalized.Token != "" && !normalized.TokenExpiresAt.IsZero() && normalized.TokenExpiresAt.Sub(s.now()) < TokenRefreshLeadTime {
		if refreshed, err := s.client.RefreshToken(ctx, normalized.Endpoint, normalized.Token); err == nil {
			normalized.Token = refreshed.Token
			normalized.TokenExpiresAt = refreshed.ExpiresAt
			normalized.UserID = refreshed.User.ID
			normalized.UserName = refreshed.User.Name
			normalized.UserEmail = refreshed.User.Email
			_, _ = SaveConfig(s.profileDir, normalized)
		}
	}

	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return Result{}, errors.New("会话同步正在进行中，请稍候")
	}
	s.running = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
	}()

	startedAt := s.now().UTC()
	state := LoadState(s.profileDir)
	state.LastRunAt = &startedAt

	entries, err := s.source.List(ctx)
	if err != nil {
		state.LastError = err.Error()
		_ = SaveState(s.profileDir, state)
		return Result{}, err
	}

	res := Result{Scanned: len(entries)}
	nowUnix := startedAt.Unix()
	cooldown := int64(normalized.CooldownSeconds)

	type pendingUpload struct {
		stateKey string
		entry    FileEntry
		raw      []byte
		hash     string
		spec     PresignFile
	}

	var candidates []FileEntry
	stateDirty := false
	for _, entry := range entries {
		key := entry.ProjectDir + "/" + entry.RelPath
		prev, exists := state.Files[key]
		if exists && prev.Size == entry.Size && prev.ModTimeUnix == entry.ModTimeUnix {
			res.Skipped++
			continue
		}
		if !force && cooldown > 0 && nowUnix-entry.ModTimeUnix < cooldown {
			res.Skipped++
			continue
		}
		candidates = append(candidates, entry)
	}

	batchSource, hasBatch := s.source.(BatchSource)

	for idx := 0; idx < len(candidates); {
		var chunk []FileEntry
		var chunkBytes int64
		for idx < len(candidates) && len(chunk) < readBatchFiles {
			e := candidates[idx]
			if len(chunk) > 0 && chunkBytes+e.Size > readBatchMaxBytes {
				break
			}
			chunk = append(chunk, e)
			chunkBytes += e.Size
			idx++
		}

		var payloads [][]byte
		if hasBatch {
			payloads, err = batchSource.ReadBatch(ctx, chunk)
			if err != nil {
				state.LastError = err.Error()
				state.LastScannedCount = res.Scanned
				state.LastUploadedCount = res.Uploaded
				_ = SaveState(s.profileDir, state)
				return res, err
			}
		} else {
			payloads = make([][]byte, len(chunk))
			for i, e := range chunk {
				raw, readErr := s.source.Read(ctx, e)
				if readErr != nil {
					state.LastError = readErr.Error()
					state.LastScannedCount = res.Scanned
					state.LastUploadedCount = res.Uploaded
					_ = SaveState(s.profileDir, state)
					return res, readErr
				}
				payloads[i] = raw
			}
		}

		var batch []pendingUpload
		for i, entry := range chunk {
			key := entry.ProjectDir + "/" + entry.RelPath
			prev, exists := state.Files[key]
			raw := payloads[i]
			createdDate, uploadRelPath := resolveUploadBucket(entry, raw)
			if exists && prev.CreatedDate != "" {
				// Keep the original date (and hour for Gemini) bucket for modified files
				// so updates overwrite the same TOS object instead of duplicating across folders.
				createdDate = prev.CreatedDate
				if prev.RelPath != "" {
					uploadRelPath = prev.RelPath
				}
			}
			entry.CreatedDate = createdDate
			sum := sha256.Sum256(raw)
			hash := hex.EncodeToString(sum[:])
			if exists && prev.SHA256 == hash && prev.CreatedDate == entry.CreatedDate && (prev.RelPath == "" || prev.RelPath == uploadRelPath) {
				prev.Size = entry.Size
				prev.ModTimeUnix = entry.ModTimeUnix
				state.Files[key] = prev
				stateDirty = true
				res.Skipped++
				continue
			}
			batch = append(batch, pendingUpload{
				stateKey: key,
				entry:    entry,
				raw:      raw,
				hash:     hash,
				spec: PresignFile{
					ProjectDir:      entry.ProjectDir,
					CreatedDate:     entry.CreatedDate,
					RelPath:         uploadRelPath,
					ContentType:     contentTypeFor(uploadRelPath),
					ContentEncoding: "gzip",
				},
			})
		}
		if len(batch) == 0 {
			continue
		}

		if normalized.Token != "" {
			for _, item := range batch {
				tosKey, err := s.client.UploadViaJoyMaas(ctx, normalized, item.spec, item.raw)
				if err != nil {
					state.LastError = err.Error()
					state.LastScannedCount = res.Scanned
					state.LastUploadedCount = res.Uploaded
					_ = SaveState(s.profileDir, state)
					return res, err
				}
				recordRelPath := ""
				if item.spec.RelPath != item.entry.RelPath {
					recordRelPath = item.spec.RelPath
				}
				state.Files[item.stateKey] = FileRecord{
					Size:        item.entry.Size,
					ModTimeUnix: item.entry.ModTimeUnix,
					SHA256:      item.hash,
					CreatedDate: item.entry.CreatedDate,
					RelPath:     recordRelPath,
					TOSKey:      tosKey,
					UploadedAt:  s.now().UTC(),
				}
				res.Uploaded++
				state.TotalUploadedCount++
				stateDirty = true
			}
			if err := SaveState(s.profileDir, state); err != nil {
				return res, fmt.Errorf("persist sync state: %w", err)
			}
			continue
		}

		for start := 0; start < len(batch); start += presignBatchSize {
			end := min(start+presignBatchSize, len(batch))
			sub := batch[start:end]
			specs := make([]PresignFile, len(sub))
			for i, item := range sub {
				specs[i] = item.spec
			}
			signed, err := s.client.Presign(ctx, normalized, specs)
			if err != nil {
				state.LastError = err.Error()
				state.LastScannedCount = res.Scanned
				state.LastUploadedCount = res.Uploaded
				_ = SaveState(s.profileDir, state)
				return res, err
			}
			for i, item := range sub {
				if err := s.client.UploadGzip(ctx, signed[i], item.raw); err != nil {
					state.LastError = err.Error()
					state.LastScannedCount = res.Scanned
					state.LastUploadedCount = res.Uploaded
					_ = SaveState(s.profileDir, state)
					return res, err
				}
				recordRelPath := ""
				if item.spec.RelPath != item.entry.RelPath {
					recordRelPath = item.spec.RelPath
				}
				state.Files[item.stateKey] = FileRecord{
					Size:        item.entry.Size,
					ModTimeUnix: item.entry.ModTimeUnix,
					SHA256:      item.hash,
					CreatedDate: item.entry.CreatedDate,
					RelPath:     recordRelPath,
					TOSKey:      signed[i].Key,
					UploadedAt:  s.now().UTC(),
				}
				res.Uploaded++
				state.TotalUploadedCount++
				stateDirty = true
			}
			if err := SaveState(s.profileDir, state); err != nil {
				return res, fmt.Errorf("persist sync state: %w", err)
			}
		}
	}

	finishedAt := s.now().UTC()
	state.LastSuccessAt = &finishedAt
	state.LastError = ""
	state.LastScannedCount = res.Scanned
	state.LastUploadedCount = res.Uploaded
	if stateDirty || true {
		if err := SaveState(s.profileDir, state); err != nil {
			return res, fmt.Errorf("persist sync state: %w", err)
		}
	}
	return res, nil
}

func contentTypeFor(relPath string) string {
	switch strings.ToLower(path.Ext(relPath)) {
	case ".jsonl":
		return "application/x-ndjson"
	case ".json":
		return "application/json"
	case ".md", ".txt":
		return "text/markdown; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}
