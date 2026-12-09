// Package songmeta keeps what the library manager knows about a song in a hidden JSON file
// in the song's folder (FileName): the header tags fixtxt removed from the song txt, the
// tempo the export measured, the findings of the last check and where organize, add,
// dedupe, remove, a restore or an undo moved the song from. The file travels with the song folder (organize
// moves whole folders), discovery ignores it like every hidden file, and cleanup never
// moves it away.
//
// Every write goes through fsops.Ops (a dry run only plans it, and ops.ReadFile returns
// the planned content), and Update writes only when the content changes. A file that
// cannot be parsed is never overwritten: Update returns an error and the caller keeps what
// it would have recorded (fixtxt then leaves the tags in the txt).
package songmeta

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/nkreimeyer/library-manager/fsops"
)

// FileName is the name of the metadata file in a song folder.
const FileName = ".library-manager.json"

// Version is the format version written to the file.
const Version = 1

// Meta is the content of a song's metadata file. Unknown JSON fields (written by a newer
// version) are kept when the file is updated.
type Meta struct {
	Version     int          `json:"version"`
	RemovedTags []RemovedTag `json:"removedTags,omitempty"`
	Tempo       *Tempo       `json:"tempo,omitempty"`
	Check       *Check       `json:"check,omitempty"`
	History     []Event      `json:"history,omitempty"`

	extra map[string]json.RawMessage
}

// RemovedTag is a header line fixtxt removed from a song txt because Melody Mania does not
// know its tag (songtxt.KnownTag).
type RemovedTag struct {
	Txt     string `json:"txt"`     // the song txt's file name
	Line    string `json:"line"`    // the line as it was, without its line break
	Removed string `json:"removed"` // when (RFC 3339, UTC)
}

// Tempo is the tempo the export measured from the song's main audio.
type Tempo struct {
	BPM        float64 `json:"bpm"`        // the tempo of the CSV: the estimate, or #BPM / k when Snapped
	Estimate   float64 `json:"estimate"`   // the estimate from the audio
	Confidence float64 `json:"confidence"` // of the estimate (0–1)
	Snapped    bool    `json:"snapped"`    // BPM is #BPM / k
	Audio      string  `json:"audio"`      // the audio file's name
	Measured   string  `json:"measured"`   // when (RFC 3339, UTC)
}

// Check is the result of the last check of the song.
type Check struct {
	Broken   bool      `json:"broken"`
	Media    bool      `json:"media"` // the media files were probed (ffprobe was found)
	Deep     bool      `json:"deep"`  // and fully decoded (-deep)
	Findings []Finding `json:"findings,omitempty"`
	Checked  string    `json:"checked"` // when the result last changed (RFC 3339, UTC)
}

// Finding is one finding of a check.
type Finding struct {
	Severity string `json:"severity"`
	Code     string `json:"code"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"` // 1-based line of the song txt
	Message  string `json:"message"`
}

// Event is a move of the song folder by the library manager.
type Event struct {
	Time   string `json:"time"`             // RFC 3339, UTC
	Action string `json:"action"`           // organize, add, dedupe, remove, restore, undo
	From   string `json:"from"`             // the folder's path before the move
	To     string `json:"to"`               // the folder's path after it
	Source string `json:"source,omitempty"` // the source's label (organize, add, dedupe, remove)
}

// Now returns the time recorded in the file; a variable for tests.
var Now = func() time.Time { return time.Now().UTC() }

// Stamp returns Now in the file's time format.
func Stamp() string { return Now().Format(time.RFC3339) }

// Path returns the metadata file of the song folder.
func Path(folder string) string { return filepath.Join(folder, FileName) }

// IsMetaFile reports whether name is the metadata file's name.
func IsMetaFile(name string) bool { return name == FileName }

// Read returns the metadata of the song folder, read through ops (nil = the disk); a
// folder without the file has an empty Meta.
func Read(ops *fsops.Ops, folder string) (Meta, error) {
	var (
		data []byte
		err  error
	)
	if ops != nil {
		data, err = ops.ReadFile(Path(folder))
	} else {
		data, err = os.ReadFile(Path(folder))
	}
	if errors.Is(err, os.ErrNotExist) {
		return Meta{}, nil
	}
	if err != nil {
		return Meta{}, err
	}
	var m Meta
	if err := m.UnmarshalJSON(data); err != nil {
		return Meta{}, fmt.Errorf("%s: %w", Path(folder), err)
	}
	return m, nil
}

// locks serializes the read-modify-write of one file (folder path -> *sync.Mutex).
var locks sync.Map

// Update reads the metadata of the song folder, lets change modify it and writes it back
// through ops if change reports a change and the content differs. It returns whether the
// file was written (or, in a dry run, planned). A file that cannot be read or parsed is
// left as it is and its error returned; it counts as an ops failure, like a failed write.
func Update(ops *fsops.Ops, folder string, change func(*Meta) bool) (bool, error) {
	folder = filepath.Clean(folder)
	mu, _ := locks.LoadOrStore(folder, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()

	m, err := Read(ops, folder)
	if err != nil {
		ops.Fail()
		return false, err
	}
	if !change(&m) {
		return false, nil
	}
	m.Version = Version
	data, err := m.MarshalJSON()
	if err != nil {
		return false, err
	}
	return ops.WriteFileAtomic(Path(folder), data)
}

// UnmarshalJSON reads the known fields and keeps the others.
func (m *Meta) UnmarshalJSON(data []byte) error {
	var all map[string]json.RawMessage
	if err := json.Unmarshal(data, &all); err != nil {
		return err
	}
	type plain Meta
	var p plain
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	*m = Meta(p)
	for _, k := range knownFields() {
		delete(all, k)
	}
	if len(all) > 0 {
		m.extra = all
	}
	return nil
}

// MarshalJSON writes the fields, the kept unknown ones included, sorted by name, in the
// report encoding (fsops.MarshalReport: two-space indent, no HTML escaping, one trailing
// newline).
func (m Meta) MarshalJSON() ([]byte, error) {
	type plain Meta
	var known bytes.Buffer
	enc := json.NewEncoder(&known)
	enc.SetEscapeHTML(false) // lyrics and tags keep their < > &
	if err := enc.Encode(plain(m)); err != nil {
		return nil, err
	}
	all := map[string]json.RawMessage{}
	if err := json.Unmarshal(known.Bytes(), &all); err != nil {
		return nil, err
	}
	for k, v := range m.extra {
		if _, ok := all[k]; !ok {
			all[k] = v
		}
	}
	return fsops.MarshalReport(all)
}

// knownFields returns the JSON names of Meta's own fields.
func knownFields() []string {
	t := reflect.TypeOf(Meta{})
	var names []string
	for i := range t.NumField() {
		if tag := t.Field(i).Tag.Get("json"); tag != "" {
			names = append(names, strings.Split(tag, ",")[0])
		}
	}
	return names
}
