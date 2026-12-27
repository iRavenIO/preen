package updates

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

type full struct{}

func (full) Write([]byte) (int, error) { return 0, unix.ENOSPC }

func TestArchive(t *testing.T) {
	data := bytes.Repeat([]byte("a"), 200_000)
	send := func(b []byte, chunked bool) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			if chunked {
				w.(http.Flusher).Flush()
			} else {
				w.Header().Set("Content-Length", strconv.Itoa(len(b)))
			}
			w.Write(b)
		}
	}
	size := int64(len(data))
	longer := append(bytes.Clone(data), 'b')
	for name, c := range map[string]struct {
		h    http.HandlerFunc
		want error
	}{
		"exact":                {send(data, false), nil},
		"exact, no length":     {send(data, true), nil},
		"one more, said":       {send(longer, false), ErrLength},
		"one more, not said":   {send(longer, true), ErrLength},
		"one less, said":       {send(data[1:], false), ErrLength},
		"one less, not said":   {send(data[1:], true), ErrLength},
		"packed":               {func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("Content-Encoding", "gzip") }, ErrOther},
		"status":               {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }, ErrStatus},
		"to http":              {http.RedirectHandler("http://"+host+"/a", http.StatusFound).ServeHTTP, ErrNotSecure},
		"to a private address": {http.RedirectHandler("https://192.168.1.1/a", http.StatusFound).ServeHTTP, ErrRefused},
		"stops before a byte":  {func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, ErrTimedOut},
		"stops in the middle": {func(w http.ResponseWriter, r *http.Request) {
			w.Write(data[:10])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}, ErrTimedOut},
	} {
		c_, _ := newTest(t, c.h)
		c_.idle = 500 * time.Millisecond
		var got bytes.Buffer
		var last int64
		err := c_.Archive(t.Context(), base+"/a.zip", size, &got, func(n int64) { last = n })
		if !errors.Is(err, c.want) || c.want == nil && err != nil {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
		if got.Len() > int(size) || c.want == nil && (!bytes.Equal(got.Bytes(), data) || last != size) {
			t.Errorf("%s: wrote %d, told %d", name, got.Len(), last)
		}
	}
}

// Bytes that keep coming keep a download alive past the silence it may have.
func TestArchiveHasNoTotalLimit(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, _ *http.Request) {
		for range 8 {
			w.Write([]byte("x"))
			w.(http.Flusher).Flush()
			time.Sleep(100 * time.Millisecond)
		}
	})
	c.idle, c.timeout = 500*time.Millisecond, 500*time.Millisecond
	var got bytes.Buffer
	if err := c.Archive(t.Context(), base+"/a", 8, &got, nil); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveRefusals(t *testing.T) {
	c, s := newTest(t, ok)
	for _, size := range []int64{0, -1, MaxArchive + 1} {
		if err := c.Archive(t.Context(), base, size, &bytes.Buffer{}, nil); !errors.Is(err, ErrLength) {
			t.Error(size, err)
		}
	}
	if err := c.Archive(t.Context(), "http://"+host, 1, &bytes.Buffer{}, nil); !errors.Is(err, ErrNotSecure) || len(s.dialed) != 0 {
		t.Error(err, s.dialed)
	}
	if err := c.Archive(t.Context(), base, 6, full{}, nil); !errors.Is(err, ErrWrite) || !errors.Is(err, unix.ENOSPC) {
		t.Error(err)
	}
}

func TestArchiveCancel(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("x"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(t.Context())
	var got bytes.Buffer
	err := c.Archive(ctx, base, 100, &got, func(int64) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
