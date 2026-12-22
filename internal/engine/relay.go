package engine

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"heroproxy/internal/profile"
	"heroproxy/internal/proxy"
)

// Resolver looks up a name without going through HeroProxy's DNS interception.
type Resolver func(ctx context.Context, host string) (string, error)

var bufs = sync.Pool{New: func() any { b := make([]byte, 32<<10); return &b }}

type counter struct {
	w io.Writer
	n *atomic.Int64
}

func (c counter) Write(b []byte) (int, error) {
	n, err := c.w.Write(b)
	c.n.Add(int64(n))
	return n, err
}

func pipe(dst net.Conn, src io.Reader, n *atomic.Int64) {
	b := bufs.Get().(*[]byte)
	defer bufs.Put(b)
	_, err := io.CopyBuffer(counter{dst, n}, struct{ io.Reader }{src}, *b)
	if cw, ok := dst.(interface{ CloseWrite() error }); ok && err == nil {
		cw.CloseWrite()
	} else {
		dst.Close()
	}
}

// Serve relays one redirected client connection according to its rule.
func (e *Engine) Serve(client net.Conn, c *Conn, resolve Resolver, dial proxy.DialFunc) {
	defer client.Close()
	if dial == nil {
		dial = proxy.Direct
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	e.mu.Lock()
	p, rule := c.prof, c.Rule
	c.cancel = func() { cancel(); client.Close() }
	e.mu.Unlock()

	host := c.Host
	if host == "" {
		host = c.IP.String()
	}
	var remote net.Conn
	var err error
	via := "Direct"
	httpFwd := (*profile.Proxy)(nil)

	switch rule.Action {
	case "Proxy", "Chain":
		if rule.Action == "Proxy" {
			if px := p.ProxyByID(rule.Ref); px != nil && px.Type == "HTTP" && p.Options.HTTPProxies && c.Port == 80 {
				httpFwd, via = px, px.Name()
				remote, err = dial(ctx, net.JoinHostPort(px.Address, strconv.Itoa(px.Port)))
				break
			}
		}
		// A sniffed DNS name is only used for rule matching unless the proxy
		// is meant to resolve names; otherwise connect to the original IP.
		dest := host
		if !DNSViaProxy(p) && c.IP.IsValid() && !e.isFake(c) {
			dest = c.IP.String()
		}
		remote, via, err = proxy.Via(ctx, dial, p, &rule, dest, c.Port)
	default:
		dest := c.IP.String()
		if e.isFake(c) && resolve != nil {
			dest, err = resolve(ctx, c.Host)
		}
		if err == nil {
			remote, err = dial(ctx, net.JoinHostPort(dest, strconv.Itoa(c.Port)))
		}
	}

	e.mu.Lock()
	c.Via = via
	if via == "" {
		c.Via = rule.Name
	}
	if err != nil {
		c.status, c.errText, c.end = "error", err.Error(), time.Now()
		e.failed++
		e.countLocked(c, c.Via)
		e.logLocked("error", "%s - %s : %v", c.App, c.Target(), err)
		e.mu.Unlock()
		return
	}
	c.status = "open"
	c.cancel = func() { client.Close(); remote.Close() }
	e.countLocked(c, c.Via)
	e.logLocked("ok", "%s - %s open through %s (rule %s)", c.App, c.Target(), c.Via, rule.Name)
	e.mu.Unlock()
	defer remote.Close()

	done := make(chan struct{})
	go func() {
		pipe(client, remote, &c.Recv)
		close(done)
	}()
	if httpFwd != nil {
		forwardHTTP(remote, client, httpFwd, c)
	} else {
		pipe(remote, client, &c.Sent)
	}
	<-done

	e.mu.Lock()
	c.status, c.end = "closed", time.Now()
	e.flushLocked(c)
	c.sr, c.rr = 0, 0
	e.logLocked("info", "%s - %s close, %s sent, %s received, lifetime %s", c.App, c.Target(),
		Size(c.Sent.Load()), Size(c.Recv.Load()), c.end.Sub(c.Start).Round(time.Second))
	e.mu.Unlock()
}

func (e *Engine) isFake(c *Conn) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	_, ok := e.fakeName[c.IP]
	return ok
}

// forwardHTTP rewrites plain HTTP requests into proxy form.
func forwardHTTP(dst net.Conn, src net.Conn, px *profile.Proxy, c *Conn) {
	br := bufio.NewReader(src)
	w := counter{dst, &c.Sent}
	for {
		req, err := http.ReadRequest(br)
		if err != nil {
			dst.Close()
			return
		}
		req.URL.Scheme, req.URL.Host = "http", req.Host
		if a := proxy.AuthHeader(px); a != "" {
			req.Header.Set("Proxy-Authorization", a)
		}
		upgrade := req.Header.Get("Upgrade") != ""
		if err := req.WriteProxy(w); err != nil {
			dst.Close()
			return
		}
		if upgrade {
			pipe(dst, br, &c.Sent)
			return
		}
	}
}

// Size formats a byte count the way Proxifier does.
func Size(n int64) string {
	switch {
	case n < 1024:
		return strconv.FormatInt(n, 10) + " bytes"
	case n < 1<<20:
		return strconv.FormatFloat(float64(n)/1024, 'f', 1, 64) + " KB"
	case n < 1<<30:
		return strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64) + " MB"
	}
	return strconv.FormatFloat(float64(n)/(1<<30), 'f', 2, 64) + " GB"
}
