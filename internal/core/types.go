package core

import (
	"time"

	"github.com/StrStark/advance-download-manager/internal/links"
)

// Status is the lifecycle state of a job.
type Status string

const (
	StatusQueued      Status = "queued"
	StatusProbing     Status = "probing"
	StatusDownloading Status = "downloading"
	StatusPaused      Status = "paused"
	StatusCompleted   Status = "completed"
	StatusFailed      Status = "failed"
)

// IsActive reports whether the job currently owns a runner.
func (s Status) IsActive() bool { return s == StatusProbing || s == StatusDownloading }

// Segment is an inclusive byte range [Start, End] of which Done bytes have
// been written starting at Start.
type Segment struct {
	Start int64 `json:"start"`
	End   int64 `json:"end"`
	Done  int64 `json:"done"`
	// Path is the network link currently or last used for this segment.
	Path string `json:"path,omitempty"`
}

func (s Segment) Remaining() int64 { return s.End - s.Start + 1 - s.Done }

// Job is a single file download. Jobs that belong to a batch carry BatchID.
type Job struct {
	ID               string            `json:"id"`
	BatchID          string            `json:"batchId,omitempty"`
	URL              string            `json:"url"`
	FinalURL         string            `json:"finalUrl,omitempty"`
	Filename         string            `json:"filename"`
	Dir              string            `json:"dir"`
	Category         string            `json:"category"`
	Size             int64             `json:"size"` // -1 when unknown
	Downloaded       int64             `json:"downloaded"`
	Status           Status            `json:"status"`
	Error            string            `json:"error,omitempty"`
	Resumable        bool              `json:"resumable"`
	SingleConn       bool              `json:"singleConn,omitempty"` // server lies about ranges
	Probed           bool              `json:"probed"`
	ETag             string            `json:"etag,omitempty"`
	LastModified     string            `json:"lastModified,omitempty"`
	ContentType      string            `json:"contentType,omitempty"`
	Connections      int               `json:"connections"`
	Segments         []Segment         `json:"segments"`
	Headers          map[string]string `json:"headers,omitempty"`
	AllowHTTP        bool              `json:"allowHttp,omitempty"`
	Position         int               `json:"position"`
	Retries          int               `json:"retries"`
	CreatedAt        int64             `json:"createdAt"`
	CompletedAt      int64             `json:"completedAt,omitempty"`
	PartialBase      string            `json:"partialBase,omitempty"`
	DestinationProof string            `json:"destinationProof,omitempty"`
	ExportPending    bool              `json:"exportPending,omitempty"`
}

// PublicView omits request credentials from RPC responses and UI events.
func (j Job) PublicView() Job {
	j.Headers = nil
	j.DestinationProof = ""
	j.PartialBase = ""
	return j
}

// Path returns the final destination path.
func (j *Job) Path() string { return joinPath(j.Dir, j.Filename) }

// PartPath returns the in-progress path.
func (j *Job) partBase() string {
	if j.PartialBase != "" {
		return j.PartialBase
	}
	return j.Filename
}
func (j *Job) PartPath() string { return joinPath(j.Dir, j.partBase()+".part") }

// Batch groups jobs that are managed as one unit.
type Batch struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Dir         string `json:"dir"`
	MaxParallel int    `json:"maxParallel"`
	Sequential  bool   `json:"sequential"`
	CreatedAt   int64  `json:"createdAt"`
}

// Settings are user preferences that affect the engine.
type Settings struct {
	DownloadDir           string `json:"downloadDir"`
	MaxActive             int    `json:"maxActive"`
	DefaultConnections    int    `json:"defaultConnections"`
	SpeedLimit            int64  `json:"speedLimit"` // bytes/s, 0 = unlimited
	MaxRetries            int    `json:"maxRetries"`
	PerHostLimit          int    `json:"perHostLimit"`
	GlobalConnectionLimit int    `json:"globalConnectionLimit"`
	UserAgent             string `json:"userAgent"`
	Theme                 string `json:"theme"` // system | dark | light
	CategorizeByType      bool   `json:"categorizeByType"`

	// MultiLink spreads each download over several network connections
	// (e.g. Ethernet + a phone hotspot). Links limits it to these link IDs;
	// empty means every connected link.
	MultiLink       bool     `json:"multiLink"`
	Links           []string `json:"links"`
	CellularConsent bool     `json:"cellularConsent"`
}

// PathStat is live per-route throughput for one download.
type PathStat struct {
	Generation   int64           `json:"generation,omitempty"`
	OwnedRanges  *RangeOwnership `json:"ownedRanges,omitempty"`
	Streams      []StreamSample  `json:"streams,omitempty"`
	LastResponse *ResponsePeer   `json:"lastResponse,omitempty"`
	Workers      int             `json:"workers"`
	Established  int             `json:"established"`
	ID           string          `json:"id"`
	Label        string          `json:"label"`
	Kind         string          `json:"kind"`
	Speed        float64         `json:"speed"`
	Conns        int             `json:"conns"`
	Bytes        int64           `json:"bytes"`
	Timing       PathTiming      `json:"timing"`
}

type RangeOwnership struct {
	Ranges         int   `json:"ranges"`
	RemainingBytes int64 `json:"remainingBytes"`
}

// ResponsePeer describes the most recent response headers on this job route.
type ResponsePeer struct {
	Family   string `json:"family,omitempty"`
	Peer     string `json:"peer"`
	Protocol string `json:"protocol"`
	Status   int    `json:"status"`
}

// StreamSample is a cumulative sample for one in-flight HTTP request.
type StreamSample struct {
	ID         uint64             `json:"id"`
	Received   int64              `json:"received"`
	Written    int64              `json:"written"`
	ReadCalls  int64              `json:"readCalls"`
	ReadMS     float64            `json:"readMs"`
	RangeBytes int64              `json:"rangeBytes,omitempty"`
	Response   *ResponsePeer      `json:"response,omitempty"`
	TCP        *links.SocketStats `json:"tcp,omitempty"`
}

// PathTiming contains cumulative worker timings limited to the live route.
type PathTiming struct {
	Reused          int64   `json:"reused,omitempty"`
	ReadCalls       int64   `json:"readCalls,omitempty"`
	PayloadReceived int64   `json:"payloadReceived,omitempty"`
	PayloadWritten  int64   `json:"payloadWritten,omitempty"`
	PermitDenied    int64   `json:"permitDenied,omitempty"`
	PermitWaiting   int64   `json:"permitWaiting,omitempty"`
	PermitWaitMS    float64 `json:"permitWaitMs,omitempty"`
	AllocationMS    float64 `json:"allocationMs,omitempty"`
	LockWaitMS      float64 `json:"lockWaitMs,omitempty"`
	RetryDelayMS    float64 `json:"retryDelayMs,omitempty"`
	DNSMS           float64 `json:"dnsMs,omitempty"`
	TCPMS           float64 `json:"tcpMs,omitempty"`
	TLSMS           float64 `json:"tlsMs,omitempty"`
	FirstByteMS     float64 `json:"firstByteMs,omitempty"`
	Stalls          int64   `json:"stalls,omitempty"`
	Requests        int64   `json:"requests"`
	Connections     int64   `json:"connections"`
	ConnectionMS    float64 `json:"connectionMs"`
	HeadersMS       float64 `json:"headersMs"`
	ReadMS          float64 `json:"readMs"`
	WriteMS         float64 `json:"writeMs"`
	RateLimitedMS   float64 `json:"rateLimitedMs"`
	Retries         int64   `json:"retries"`
	Failures        int64   `json:"failures"`
	Throttled       int64   `json:"throttled"`
}

// Progress is the light-weight, high-frequency update sent to the UI.
type Progress struct {
	ElapsedSeconds int64      `json:"elapsedSeconds"`
	ID             string     `json:"id"`
	Status         Status     `json:"status"`
	Downloaded     int64      `json:"downloaded"`
	Size           int64      `json:"size"`
	Speed          float64    `json:"speed"` // bytes/s, smoothed
	Segments       []Segment  `json:"segments"`
	Conns          int        `json:"conns"` // live connections
	Paths          []PathStat `json:"paths,omitempty"`
}

// Emitter delivers engine events to whatever frontend is attached.
type Emitter interface {
	Emit(event string, data any)
}

type nopEmitter struct{}

func (nopEmitter) Emit(string, any) {}

// elapsedSinceAdded includes queued and paused intervals. A negative result means unknown.
func elapsedSinceAdded(start, end int64) int64 {
	if start <= 0 || end < start {
		return -1
	}
	return (end - start) / 1000
}

func (j Job) TotalSeconds() int64 { return elapsedSinceAdded(j.CreatedAt, j.CompletedAt) }

func now() int64 { return time.Now().UnixMilli() }
