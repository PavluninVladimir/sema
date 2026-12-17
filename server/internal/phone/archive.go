package phone

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"
)

type Journal struct{ Dir string }

type Entry struct {
	ID        string    `json:"id"`
	Direction string    `json:"direction"`
	Number    string    `json:"number,omitempty"`
	Purpose   string    `json:"purpose,omitempty"`
	Started   time.Time `json:"started"`
	Finished  time.Time `json:"finished"`
}

type Recording struct {
	journal Journal
	entry   Entry
	temp    string
	caller  *os.File
	reply   *os.File
	text    *os.File
	mu      sync.Mutex
}

var journalID = regexp.MustCompile(`^[a-f0-9]{32}$`)

func (j Journal) Ready() error {
	if j.Dir == "" {
		return errors.New("каталог журнала звонков не задан")
	}
	return os.MkdirAll(j.Dir, 0700)
}

func (j Journal) Start(direction, number, purpose string) (*Recording, error) {
	if err := j.Ready(); err != nil {
		return nil, err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(j.Dir, ".call-")
	if err != nil {
		return nil, err
	}
	rec := &Recording{journal: j, temp: dir, entry: Entry{ID: hex.EncodeToString(id[:]), Direction: direction,
		Number: number, Purpose: purpose, Started: time.Now().UTC()}}
	for _, track := range []struct {
		name string
		file **os.File
	}{{"caller.wav", &rec.caller}, {"sema.wav", &rec.reply}, {"transcript.txt", &rec.text}} {
		file, err := os.OpenFile(filepath.Join(dir, track.name), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if err != nil {
			rec.discard()
			return nil, err
		}
		*track.file = file
		if filepath.Ext(track.name) == ".wav" {
			if _, err := file.Write(wavHeader(0)); err != nil {
				rec.discard()
				return nil, err
			}
		}
	}
	return rec, nil
}

func (r *Recording) discard() {
	for _, file := range []*os.File{r.caller, r.reply, r.text} {
		if file != nil {
			_ = file.Close()
		}
	}
	_ = os.RemoveAll(r.temp)
}

func wavHeader(size uint32) []byte {
	var buf bytes.Buffer
	write := func(v any) { _ = binary.Write(&buf, binary.LittleEndian, v) }
	buf.WriteString("RIFF")
	write(size + 36)
	buf.WriteString("WAVEfmt ")
	write(uint32(16))
	write(uint16(1)) // PCM
	write(uint16(1)) // моно
	write(uint32(SampleRate))
	write(uint32(SampleRate * 2))
	write(uint16(2))
	write(uint16(16))
	buf.WriteString("data")
	write(size)
	return buf.Bytes()
}

func (r *Recording) Audio(fromSema bool, data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	track := r.caller
	if fromSema {
		track = r.reply
	}
	_, err := track.Write(data)
	return err
}

func (r *Recording) Transcript(speaker, text string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, err := fmt.Fprintf(r.text, "%s · %s\n%s\n\n", time.Now().UTC().Format("15:04:05"), speaker, text)
	return err
}

func (r *Recording) Finish() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	defer r.caller.Close()
	defer r.reply.Close()
	defer r.text.Close()
	for _, file := range []*os.File{r.caller, r.reply} {
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if _, err := file.WriteAt(wavHeader(uint32(info.Size()-44)), 0); err != nil {
			return err
		}
		if err := file.Sync(); err != nil {
			return err
		}
	}
	if err := r.text.Sync(); err != nil {
		return err
	}
	r.entry.Finished = time.Now().UTC()
	raw, err := json.Marshal(r.entry)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(r.temp, "call.json"), raw, 0600); err != nil {
		return err
	}
	return os.Rename(r.temp, filepath.Join(r.journal.Dir, r.entry.ID))
}

func (j Journal) List() ([]Entry, error) {
	files, err := os.ReadDir(j.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []Entry
	for _, dir := range files {
		if !dir.IsDir() || !journalID.MatchString(dir.Name()) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(j.Dir, dir.Name(), "call.json"))
		var item Entry
		if err == nil && json.Unmarshal(raw, &item) == nil && item.ID == dir.Name() {
			entries = append(entries, item)
		}
	}
	sort.Slice(entries, func(i, k int) bool { return entries[i].Started.After(entries[k].Started) })
	return entries, nil
}

func (j Journal) Attachment(id, name string) (string, error) {
	if !journalID.MatchString(id) {
		return "", os.ErrNotExist
	}
	switch name {
	case "caller.wav", "sema.wav", "transcript.txt":
		return filepath.Join(j.Dir, id, name), nil
	default:
		return "", os.ErrNotExist
	}
}
