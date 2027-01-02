package helper

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/selfupdate"
)

// A new data file for the parts that run as root: the firewall's lists, the
// geo tables and the malware rules. The app sends the bytes, never a path. They
// go into a file of root's own, and datafile.Install, which checks signature,
// kind, content and version, puts the file into root's folder. The sum the
// client announces only finds a broken transfer; the signature is the check.

// MaxDataPart is the most bytes of one part, decoded. In base64 it fits a
// message.
const MaxDataPart = 32 << 10

const (
	// dataIdle is how long a transfer lives without a part.
	dataIdle = 60 * time.Second
	// dataDirRel is the folder of the temporary file, below root's home, which
	// is closed to others.
	dataDirRel = heldDirRel + "/incoming"
	// dataFrame is the most bytes a data file has besides its body: the header
	// (at most 64 KiB), the lengths and the signature, and what compression adds
	// to a body that does not shrink.
	dataFrame = 128 << 10
	// maxDataFile is the largest file package datafile reads.
	maxDataFile = 257 << 20

	actionDataInstall = "data-install"

	dataBegunType     = "data_begun"
	dataPartType      = "data_part"
	dataInstalledType = "data_installed"
	dataFailedText    = "the data could not be installed"
	dataStoreText     = "the data could not be kept while it arrives"
	dataUnknownText   = "no such transfer"
	dataReloadText    = "The new data is installed, but not all of it is in use yet."
	dataRecordText    = "The new data is installed, but the helper's record of it could not be completed."
)

// dataTemp is the name of a temporary file, so that a start removes only those.
var dataTemp = regexp.MustCompile(`^data-[0-9a-f]{32}\.part$`)

// dataLimit is the most bytes a file of the kind may have; false for a kind the
// helper does not take. The specs of package datafile name no number for a
// whole file: a list has one for its body, the other two only the bound of
// every data file.
func dataLimit(kind string) (int64, bool) {
	switch {
	case kind == PreenKind:
		return selfupdate.MaxPackage, true
	case datafile.IsBlocklistKind(kind):
		return datafile.MaxBlocklistBody + dataFrame, true
	case kind == datafile.GeoCityKind, kind == datafile.MalwareKind,
		kind == datafile.GeoIPKind, kind == datafile.GeoMapKind, kind == datafile.GeoShapesKind:
		return maxDataFile, true
	}
	return 0, false
}

// dataFields checks the fields of the data ops but the token.
func (r *Request) dataFields(w *wire) *Error {
	if w.Kind != nil {
		if _, ok := dataLimit(*w.Kind); !ok {
			return bad("kind is a list of the firewall, a geo table, malware or preen")
		}
		r.Kind = *w.Kind
	}
	if w.Size != nil {
		if *w.Size < 1 {
			return bad("size is a number from 1")
		}
		r.Size = *w.Size
	}
	if r.Op == OpDataBegin && r.SHA256 == "" {
		return bad("sha256 is 64 lower-case hex digits")
	}
	if w.Index != nil {
		if *w.Index < 0 {
			return bad("index is a number from 0")
		}
		r.Index = *w.Index
	}
	if w.Bytes != nil {
		if len(*w.Bytes) > base64.StdEncoding.EncodedLen(MaxDataPart) {
			return bad("a part holds at most %d bytes", MaxDataPart)
		}
		b, err := base64.StdEncoding.Strict().DecodeString(*w.Bytes)
		if err != nil || len(b) == 0 || len(b) > MaxDataPart {
			return bad("bytes is 1 to %d bytes in base64", MaxDataPart)
		}
		r.Bytes = b
	}
	return nil
}

// DataConfig is what NewDataInstall needs. All but Reload, Log and Idle are
// required.
type DataConfig struct {
	// Home is root's home, with no link in it. The temporary file lies below it.
	Home string
	// Places gives root's places of a kind.
	Places func(kind string) datafile.Places
	// Version is the version of Preen a file must be able to work with.
	Version string
	// Record writes one line into the helper's record.
	Record func(records.RootRecord) error
	// Reload makes the running parts use the new file of a kind. It runs after
	// the install; an error says that the earlier data is still in use.
	Reload func(ctx context.Context, kind string) error
	// Preen installs a newer version of Preen itself; nil takes none.
	Preen PreenInstaller
	// Log takes a line for the helper's own log.
	Log func(string)
	// Idle is the time without a part after which a transfer ends; dataIdle
	// when 0.
	Idle time.Duration
}

// DataInstall takes one data file at a time, for the whole helper.
type DataInstall struct {
	cfg DataConfig
	uid uint32

	mu  sync.Mutex
	cur *transfer
}

// transfer is the one file that arrives. Guarded by DataInstall.mu, but for
// what data_end reads after it set ending.
type transfer struct {
	conn  *Conn
	token string
	kind  string
	size  int64
	sum   string

	dir  int // the open folder of the file
	name string
	file *os.File
	hash hash.Hash
	got  int64
	next int
	// ending is set while the file is installed: nothing else ends it then.
	ending bool
	timer  *time.Timer
}

// NewDataInstall makes the receiver and removes what an earlier helper left. A
// folder that cannot be looked at is logged; a transfer then meets it again.
func NewDataInstall(cfg DataConfig) (*DataInstall, error) {
	if !filepath.IsAbs(cfg.Home) || filepath.Clean(cfg.Home) != cfg.Home || cfg.Home == "/" {
		return nil, errors.New("the home folder must be a full path")
	}
	if cfg.Places == nil || cfg.Record == nil {
		return nil, errors.New("the places of the data and a record are required")
	}
	if cfg.Idle <= 0 {
		cfg.Idle = dataIdle
	}
	if cfg.Log == nil {
		cfg.Log = func(s string) { fmt.Fprintln(os.Stderr, "preen-helper:", s) }
	}
	d := &DataInstall{cfg: cfg, uid: uint32(os.Geteuid())}
	if err := d.sweep(); err != nil {
		cfg.Log("data: the folder of new data could not be cleaned: " + err.Error())
	}
	return d, nil
}

// sweep removes the temporary files of an earlier helper. It makes no folder
// and follows no link.
func (d *DataInstall) sweep() error {
	fd, err := walkHome(d.cfg.Home, dataDirRel, d.uid, false)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), "incoming")
	defer f.Close()
	names, err := f.Readdirnames(-1)
	for _, n := range names {
		if dataTemp.MatchString(n) {
			err = errors.Join(err, unix.Unlinkat(fd, n, 0))
		}
	}
	return err
}

// Close ends the transfer that goes on, when the helper leaves.
func (d *DataInstall) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cur != nil && !d.cur.ending {
		d.endLocked(d.cur)
	}
}

// drop ends the transfer of a connection that went away. One that is being
// installed goes on to its end.
func (d *DataInstall) drop(c *Conn) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if t := d.cur; t != nil && t.conn == c && !t.ending {
		d.endLocked(t)
	}
}

// endLocked removes the temporary file and frees the place for the next.
func (d *DataInstall) endLocked(t *transfer) {
	t.timer.Stop()
	_ = t.file.Close()
	if err := unix.Unlinkat(t.dir, t.name, 0); err != nil {
		d.cfg.Log("data: the temporary file was not removed: " + err.Error())
	}
	_ = unix.Close(t.dir)
	if d.cur == t {
		d.cur = nil
	}
}

// armLocked starts the time without a part anew. A timer that fired while a
// part was being taken finds another one in its place and ends nothing.
func (d *DataInstall) armLocked(t *transfer) {
	if t.timer != nil {
		t.timer.Stop()
	}
	var tm *time.Timer
	tm = time.AfterFunc(d.cfg.Idle, func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.cur == t && t.timer == tm && !t.ending {
			d.endLocked(t)
		}
	})
	t.timer = tm
}

func randomHex() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func (d *DataInstall) begin(c *Conn, req Request) (string, *Error) {
	limit, ok := dataLimit(req.Kind)
	if !ok {
		return "", bad("kind is a list of the firewall, a geo table, malware or preen")
	}
	if req.Kind == PreenKind && d.cfg.Preen == nil {
		return "", &Error{CodeUnsupported, "this helper does not update Preen"}
	}
	if req.Size > limit {
		return "", &Error{CodeTooLarge, fmt.Sprintf("a file of this kind has at most %d bytes", limit)}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cur != nil {
		return "", &Error{CodeBusy, "another data file is on its way"}
	}
	// Close cancels first and drops then, so a connection that is not closed
	// here is still to be dropped.
	if c.closed() {
		return "", &Error{CodeCancelled, "the connection is closed"}
	}
	t, err := d.open()
	if err != nil {
		d.cfg.Log("data: " + err.Error())
		return "", &Error{CodeFailed, dataStoreText}
	}
	t.conn, t.kind, t.size, t.sum = c, req.Kind, req.Size, req.SHA256
	d.cur = t
	d.armLocked(t)
	return t.token, nil
}

// open makes the temporary file. Its name is not the token, and it is new:
// nothing that is there already is opened.
func (d *DataInstall) open() (*transfer, error) {
	token, err := randomHex()
	if err != nil {
		return nil, err
	}
	name, err := randomHex()
	if err != nil {
		return nil, err
	}
	name = "data-" + name + ".part"
	dir, err := walkHome(d.cfg.Home, dataDirRel, d.uid, true)
	if err != nil {
		return nil, err
	}
	fd, err := unix.Openat(dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		unix.Close(dir)
		return nil, err
	}
	return &transfer{token: token, dir: dir, name: name, file: os.NewFile(uintptr(fd), name), hash: sha256.New()}, nil
}

// findLocked gives the transfer of the token when it is this connection's.
// Another connection's token gets the answer of one that does not exist, and
// its transfer goes on.
func (d *DataInstall) findLocked(c *Conn, token string) (*transfer, *Error) {
	t := d.cur
	if t == nil || t.conn != c || subtle.ConstantTimeCompare([]byte(t.token), []byte(token)) != 1 {
		return nil, &Error{CodeUnknownTransfer, dataUnknownText}
	}
	if t.ending {
		return nil, &Error{CodeBusy, "the data is being installed"}
	}
	return t, nil
}

// part takes the next part. A part out of order, or one byte too many, ends the
// transfer: a client that lost count begins again.
func (d *DataInstall) part(c *Conn, req Request) *Error {
	d.mu.Lock()
	defer d.mu.Unlock()
	t, e := d.findLocked(c, req.Token)
	if e != nil {
		return e
	}
	if req.Index != t.next {
		d.endLocked(t)
		return bad("part %d came where part %d was due; the transfer is ended", req.Index, t.next)
	}
	if int64(len(req.Bytes)) > t.size-t.got {
		d.endLocked(t)
		return &Error{CodeTooLarge, "more bytes than announced; the transfer is ended"}
	}
	if _, err := t.file.Write(req.Bytes); err != nil {
		d.endLocked(t)
		d.cfg.Log("data: " + err.Error())
		return &Error{CodeFailed, dataStoreText}
	}
	t.hash.Write(req.Bytes)
	t.got += int64(len(req.Bytes))
	t.next++
	d.armLocked(t)
	return nil
}

func (d *DataInstall) abort(c *Conn, token string) *Error {
	d.mu.Lock()
	defer d.mu.Unlock()
	t, e := d.findLocked(c, token)
	if e != nil {
		return e
	}
	d.endLocked(t)
	return nil
}

// whole checks that every byte came and marks the transfer as ending.
func (d *DataInstall) whole(c *Conn, token string) (*transfer, *Error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	t, e := d.findLocked(c, token)
	if e != nil {
		return nil, e
	}
	if t.got != t.size {
		d.endLocked(t)
		return nil, bad("%d of %d bytes came; the transfer is ended", t.got, t.size)
	}
	if hex.EncodeToString(t.hash.Sum(nil)) != t.sum {
		d.endLocked(t)
		return nil, bad("the bytes do not have the sum announced; the transfer is ended")
	}
	t.ending = true
	t.timer.Stop()
	return t, nil
}

// dataInstalledMsg is the answer of data_end. Loaded is false when the running
// parts still use the earlier data; Problem says so in words.
type dataInstalledMsg struct {
	head
	Kind    string `json:"kind"`
	Version int64  `json:"version"`
	Loaded  bool   `json:"loaded"`
	Problem string `json:"problem,omitempty"`
}

type dataBegunMsg struct {
	head
	Token string `json:"token"`
}

type dataPartMsg struct {
	head
	Index int `json:"index"`
}

// end installs the whole file for the person. The record gets a line before and
// after, as for the other changes root makes: without the first nothing is
// installed.
func (d *DataInstall) end(ctx context.Context, p root.Person, c *Conn, token string) (dataInstalledMsg, *Error) {
	t, e := d.whole(c, token)
	if e != nil {
		return dataInstalledMsg{}, e
	}
	defer func() {
		d.mu.Lock()
		d.endLocked(t)
		d.mu.Unlock()
	}()
	line := func(state records.RootState, reason, detail string) error {
		err := d.cfg.Record(records.RootRecord{Action: actionDataInstall, State: state, Person: p.UID(), Label: t.kind, Reason: reason, Detail: detail})
		if err != nil {
			d.cfg.Log("data: the record could not be written: " + err.Error())
		}
		return err
	}
	if line(records.RootAsked, "", "sha256 "+t.sum) != nil {
		return dataInstalledMsg{}, &Error{CodeFailed, "the helper's record could not be written, so nothing was installed"}
	}
	spec, ok := datafile.SpecOf(t.kind)
	if !ok {
		_ = line(records.RootRefused, string(datafile.KindWrongKind), "")
		return dataInstalledMsg{}, &Error{CodeFailed, dataFailedText}
	}
	h, err := datafile.Install(d.cfg.Places(t.kind), t.kind, d.cfg.Version, filepath.Join(d.cfg.Home, dataDirRel, t.name), spec)
	if err != nil {
		e, state := d.refusal(err)
		_ = line(state, e.Code, err.Error())
		return dataInstalledMsg{}, e
	}
	m := dataInstalledMsg{Kind: t.kind, Version: h.Version, Loaded: true}
	detail := fmt.Sprintf("version %d", h.Version)
	if d.cfg.Reload != nil {
		if err := d.cfg.Reload(ctx, t.kind); err != nil {
			d.cfg.Log("data: " + t.kind + " is installed but not in use: " + err.Error())
			m.Loaded, m.Problem = false, dataReloadText
			detail += "; not in use yet: " + err.Error()
		}
	}
	if line(records.RootDone, "", detail) != nil && m.Problem == "" {
		m.Problem = dataRecordText
	}
	return m, nil
}

// refusal gives the answer for an error of the install. A reason that lies in
// the file is its own code, in the word of package datafile. Anything else can
// name a place: it goes to the log only.
func (d *DataInstall) refusal(err error) (*Error, records.RootState) {
	var de *datafile.Error
	if errors.As(err, &de) && de.Kind != datafile.KindUnsafePlace && de.Kind != datafile.KindNoData {
		return &Error{string(de.Kind), de.Detail}, records.RootRefused
	}
	d.cfg.Log("data: " + err.Error())
	return &Error{CodeFailed, dataFailedText}, records.RootFailed
}

// data answers the data ops. The gate of every op let the person in: the signed
// app and an administrator, as for a change of the firewall. data_end takes the
// slot of a firewall change, so the two never cross; when it is taken the
// transfer stays, and the client may ask again within its time.
func (h *Handler) data(c *Conn, p root.Person, req Request) []byte {
	d, id := h.cfg.Data, req.ID
	if d == nil {
		return errReply(id, CodeUnsupported, "this helper takes no new data")
	}
	switch req.Op {
	case OpDataBegin:
		token, e := d.begin(c, req)
		if e != nil {
			return errOf(id, e)
		}
		return marshal(dataBegunMsg{head: head{ID: id, Type: dataBegunType}, Token: token})
	case OpDataPart:
		if e := d.part(c, req); e != nil {
			return errOf(id, e)
		}
		return marshal(dataPartMsg{head: head{ID: id, Type: dataPartType}, Index: req.Index})
	case OpDataAbort:
		if e := d.abort(c, req.Token); e != nil {
			return errOf(id, e)
		}
		return marshal(head{ID: id, Type: "ok"})
	}
	if d.kindOf(c, req.Token) == PreenKind {
		return h.preenEnd(c, p, req)
	}
	j, ctx, e := h.beginFw(c, req.Op, id)
	if e != nil {
		return errOf(id, e)
	}
	defer h.end(j)
	if ctx.Err() != nil {
		return errReply(id, CodeCancelled, cancelledText)
	}
	m, e := d.end(context.WithoutCancel(ctx), p, c, req.Token)
	if e != nil {
		return errOf(id, e)
	}
	m.head = head{ID: id, Type: dataInstalledType}
	return marshal(m)
}
