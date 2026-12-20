package core

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"
)

type EditRequest struct {
	ID               string `json:"id"`
	URL              string `json:"url"`
	Filename         string `json:"filename"`
	DestinationProof string `json:"destinationProof"`
	AllowHTTP        bool   `json:"allowHttp"`
	Restart          bool   `json:"restart"`
	PreviousURL      string `json:"previousUrl"`
	PreviousName     string `json:"previousName"`
	PreviousBytes    int64  `json:"previousBytes"`
}

type EditResult struct {
	RestartRequired bool `json:"restartRequired"`
	Job             *Job `json:"job,omitempty"`
}

func compatibleSource(old Job, p ProbeResult) bool {
	// Validators are scoped to a resource. An equal size or tag on another
	// server, including synthetic FTP/SFTP timestamps, is not proof.
	return old.Probed && !old.SingleConn && old.Resumable && p.Resumable &&
		old.Size > 0 && old.Size == p.Size && len(old.Segments) > 0 &&
		strings.HasPrefix(old.FinalURL, "https://") && old.FinalURL == p.FinalURL &&
		len(old.ETag) > 2 && old.ETag[0] == '"' && old.ETag[len(old.ETag)-1] == '"' &&
		!strings.ContainsAny(old.ETag[1:len(old.ETag)-1], "\"\r\n") && old.ETag == p.ETag
}

func (m *Manager) EditPaused(ctx context.Context, req EditRequest) (EditResult, error) {
	var result EditResult
	old, ok := m.Job(req.ID)
	if !ok || old.Status != StatusPaused || old.Filename != req.PreviousName || old.URL != req.PreviousURL || old.Downloaded != req.PreviousBytes {
		return result, errors.New("download changed; reopen Edit on a paused download")
	}
	name := req.Filename
	if name == "" || name != strings.TrimSpace(name) || SanitizeFilename(name) != name || len(name) > 245 || req.DestinationProof == "" {
		return result, errors.New("check the filename and destination")
	}
	next := old
	next.Filename = name
	next.Category = CategoryFor(name)
	next.DestinationProof = req.DestinationProof
	if old.Probed && name != old.Filename && next.PartialBase == "" {
		next.PartialBase = old.Filename
	}
	if next.PartialBase != "" && strings.EqualFold(name, next.PartialBase+".part") {
		return result, errors.New("filename conflicts with private staging")
	}
	next.URL = directLink(strings.TrimSpace(req.URL))
	if next.URL != old.URL {
		if err := validateDownloadURL(next.URL, old.Headers, req.AllowHTTP); err != nil {
			return result, err
		}
		from, parseErr := url.Parse(old.URL)
		to, _ := url.Parse(next.URL)
		if parseErr != nil {
			return result, errors.New("invalid previous URL")
		}
		if (from.Scheme == "https" || from.Scheme == "ftps" || from.Scheme == "sftp") && (to.Scheme == "http" || to.Scheme == "ftp") {
			return result, errors.New("cannot downgrade a secure download")
		}
		if len(old.Headers) > 0 && !sameOrigin(from, to) {
			return result, errors.New("cannot transfer saved credentials to a different origin")
		}
		next.AllowHTTP = req.AllowHTTP
		routes, err := m.routesFor(&next)
		if err != nil {
			return result, err
		}
		probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		p, err := m.ProbeOnRoute(probeCtx, routes[0], next.URL, old.Headers)
		if err != nil {
			return result, errors.New(TransferError(err))
		}
		if !compatibleSource(old, p) {
			if old.Downloaded > 0 && !req.Restart {
				return EditResult{RestartRequired: true}, nil
			}
			// No file is truncated here. The ordinary fresh-start path runs on Resume.
			next.Downloaded = 0
			next.Segments = nil
			next.SingleConn = false
		}
		next.Size, next.Resumable, next.FinalURL = p.Size, p.Resumable, p.FinalURL
		next.ETag, next.LastModified, next.ContentType = p.ETag, p.LastModified, p.ContentType
		next.Error = ""
		next.Retries = 0
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	m.persistMu.Lock()
	defer m.persistMu.Unlock()
	m.mu.Lock()
	current := m.jobs[old.ID]
	if current == nil || current.Status != StatusPaused || m.runners[old.ID] != nil || current.URL != old.URL || current.Filename != old.Filename || current.Downloaded != old.Downloaded || current.DestinationProof != old.DestinationProof {
		m.mu.Unlock()
		return result, errors.New("download still stopping or changed; reopen Edit")
	}
	for id, j := range m.jobs {
		if id != old.ID && j.Status != StatusCompleted && strings.EqualFold(j.Filename, name) {
			m.mu.Unlock()
			return result, errors.New("filename already in use")
		}
	}
	*current = next
	m.dirty = true
	m.mu.Unlock()
	if m.store != nil {
		if err := m.store.Save(m.Snapshot()); err != nil {
			m.mu.Lock()
			if j := m.jobs[old.ID]; j != nil && j.Status == StatusPaused && m.runners[old.ID] == nil {
				*j = old
			}
			m.mu.Unlock()
			return result, errors.New("could not persist edit; check storage and reopen the download")
		}
	}
	latest, ok := m.Job(old.ID)
	if !ok {
		return result, errors.New("download was removed")
	}
	view := latest.PublicView()
	m.emit.Emit(EventJob, view)
	return EditResult{Job: &view}, nil
}
