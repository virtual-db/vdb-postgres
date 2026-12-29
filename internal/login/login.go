// Package login lets the Source decide every login. VDB passes the exchange
// between the client and the Source on, and stores no password.
package login

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/virtual-db/vdb-postgres/internal/postgres"
	"github.com/virtual-db/vdb-postgres/internal/source"
)

// Login checks clients against the Source.
type Login struct {
	Source      *source.Source
	AskPassword bool // on TLS, ask for the password at once
	AllowTrust  bool // accept a login the Source asks no proof for
}

// The requests of PostgreSQL's authentication message.
const (
	authOK        = 0
	authCleartext = 3
	authMD5       = 5
	authSASL      = 10
	authContinue  = 11
	authFinal     = 12
)

const longest = 1 << 16 // no authentication message is near this

// refusal is an error the client is told, as PostgreSQL would.
type refusal struct{ state, msg string }

func (r refusal) Error() string { return r.msg }

// Check is the engine's login hook.
func (l *Login) Check(client net.Conn, in *bufio.Reader, secure bool, params map[string]string) error {
	err := l.check(client, in, secure, params)
	var r refusal
	if errors.As(err, &r) {
		_ = send(client, 'E', []byte("SFATAL\x00VFATAL\x00C"+r.state+"\x00M"+r.msg+"\x00\x00"))
	}
	return err
}

func (l *Login) check(client net.Conn, in *bufio.Reader, secure bool, params map[string]string) error {
	user := params["user"]
	db := params["database"]
	if db == "" {
		db = user
	}
	if user == "" {
		return refusal{"28000", "no user name"}
	}
	if user == postgres.Admin {
		return refusal{"28000", "this name is VDB's own"}
	}
	if l.AskPassword && secure {
		return l.withPassword(client, in, user, db)
	}

	src, r, err := l.dial(user, db)
	if err != nil {
		return refusal{"08006", "VDB cannot reach the Source to check the login: " + err.Error()}
	}
	defer src.Close()
	challenged := false
	for {
		kind, body, err := read(r)
		if err != nil {
			return refusal{"08006", "the Source closed the connection during the login"}
		}
		switch kind {
		case 'N', 'v':
			continue
		case 'E':
			_ = send(client, 'E', body) // the Source's own words
			return fmt.Errorf("the Source refused %q", user)
		case 'R':
		default:
			return refusal{"08P01", "the Source did not ask for a login the way PostgreSQL does"}
		}
		if len(body) < 4 {
			return refusal{"08P01", "a short authentication message from the Source"}
		}
		request := binary.BigEndian.Uint32(body)
		switch request {
		case authOK:
			if !challenged && !l.AllowTrust {
				return refusal{"28000", "the Source lets VDB in as this user without a password, so VDB cannot tell who is asking; " +
					"require a password on the Source, or set VDB_ALLOW_SOURCE_TRUST=on"}
			}
			_ = send(src, 'X', nil)
			return nil // PostgreSQL in VDB sends the client its AuthenticationOk
		case authFinal:
			if err := send(client, 'R', body); err != nil {
				return err
			}
			continue
		case authCleartext:
			if !secure {
				return refusal{"28000", "the Source asks for the password itself, which VDB only takes over TLS"}
			}
		case authSASL:
			body = withoutChannelBinding(body)
		case authMD5, authContinue:
		default:
			return refusal{"0A000", "VDB cannot pass on the login method of the Source for this user"}
		}
		challenged = true
		if err := send(client, 'R', body); err != nil {
			return err
		}
		kind, answer, err := read(in)
		if err != nil {
			return err
		}
		if kind != 'p' {
			return refusal{"08P01", "expected an authentication answer"}
		}
		// A client that could bind to its TLS connection says so, and the
		// Source, which offered that, takes it for an attack. Only the
		// password itself gets such a client in.
		if request == authSASL && secure && clientCouldBind(answer) {
			src.Close()
			return l.withPassword(client, in, user, db)
		}
		if err := send(src, 'p', answer); err != nil {
			return err
		}
	}
}

// withPassword asks for the password inside TLS and logs in to the Source with
// it. It is neither logged nor kept.
func (l *Login) withPassword(client net.Conn, in *bufio.Reader, user, db string) error {
	if err := send(client, 'R', binary.BigEndian.AppendUint32(nil, authCleartext)); err != nil {
		return err
	}
	kind, answer, err := read(in)
	if err != nil {
		return err
	}
	password, _, ok := bytes.Cut(answer, []byte{0})
	if kind != 'p' || !ok || len(password) == 0 {
		return refusal{"28P01", "expected a password"}
	}
	tlsConfig, optional, err := l.Source.TLS()
	if err != nil {
		return err
	}
	cfg, err := pgconn.ParseConfig("sslmode=disable")
	if err != nil {
		return err
	}
	host, port, err := net.SplitHostPort(l.Source.Address())
	if err != nil {
		return err
	}
	var n uint16
	if _, err := fmt.Sscan(port, &n); err != nil {
		return err
	}
	cfg.Host, cfg.Port, cfg.User, cfg.Password, cfg.Database, cfg.TLSConfig, cfg.Fallbacks = host, n, user, string(password), db, tlsConfig, nil
	if optional {
		cfg.Fallbacks = []*pgconn.FallbackConfig{{Host: host, Port: n}}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := pgconn.ConnectConfig(ctx, cfg)
	if err != nil {
		var pe *pgconn.PgError
		if errors.As(err, &pe) {
			return refusal{pe.Code, pe.Message}
		}
		return refusal{"08006", "VDB cannot reach the Source to check the login"}
	}
	return c.Close(ctx)
}

// dial opens the connection a relayed login goes over.
func (l *Login) dial(user, db string) (net.Conn, *bufio.Reader, error) {
	tlsConfig, optional, err := l.Source.TLS()
	if err != nil {
		return nil, nil, err
	}
	c, err := l.connect(tlsConfig, optional)
	if err != nil && optional {
		c, err = l.connect(nil, false) // as libpq's prefer: once more, without TLS
	}
	if err != nil {
		return nil, nil, err
	}
	hello := binary.BigEndian.AppendUint32(make([]byte, 4), 3<<16)
	for _, p := range []string{"user", user, "database", db, "application_name", "vdb-login"} {
		hello = append(append(hello, p...), 0)
	}
	hello = append(hello, 0)
	binary.BigEndian.PutUint32(hello, uint32(len(hello)))
	if _, err := c.Write(hello); err != nil {
		c.Close()
		return nil, nil, err
	}
	return c, bufio.NewReader(c), nil
}

// connect dials the Source and starts TLS when tlsConfig is set. With
// optional, a Source that declines TLS keeps the plain connection.
func (l *Login) connect(tlsConfig *tls.Config, optional bool) (net.Conn, error) {
	c, err := net.DialTimeout("tcp", l.Source.Address(), 10*time.Second)
	if err != nil {
		return nil, err
	}
	_ = c.SetDeadline(time.Now().Add(time.Minute))
	if tlsConfig == nil {
		return c, nil
	}
	answer := make([]byte, 1)
	_, err = c.Write(binary.BigEndian.AppendUint32([]byte{0, 0, 0, 8}, 80877103))
	if err == nil {
		_, err = io.ReadFull(c, answer)
	}
	if err == nil && answer[0] != 'S' {
		if optional && answer[0] == 'N' {
			return c, nil
		}
		err = errors.New("the Source does not offer TLS (VDB_SOURCE_TLS)")
	}
	if err == nil {
		t := tls.Client(c, tlsConfig)
		if err = t.Handshake(); err == nil {
			return t, nil
		}
	}
	c.Close()
	return nil, err
}

// withoutChannelBinding removes the methods that bind a login to one TLS
// connection: the client's and the Source's are two different ones.
func withoutChannelBinding(body []byte) []byte {
	out := slices.Clone(body[:4])
	for _, m := range strings.Split(string(body[4:]), "\x00") {
		if m != "" && !strings.HasSuffix(m, "-PLUS") {
			out = append(append(out, m...), 0)
		}
	}
	return append(out, 0)
}

// clientCouldBind reads a SASLInitialResponse: a mechanism, a length, and
// SCRAM's first message, which starts "y" when the client supports binding and
// believes the server does not.
func clientCouldBind(answer []byte) bool {
	_, rest, ok := bytes.Cut(answer, []byte{0})
	return ok && len(rest) > 5 && rest[4] == 'y'
}

func send(w io.Writer, kind byte, body []byte) error {
	_, err := w.Write(append(binary.BigEndian.AppendUint32([]byte{kind}, uint32(len(body)+4)), body...))
	return err
}

func read(r io.Reader) (byte, []byte, error) {
	var head [5]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(head[1:])
	if n < 4 || n > longest {
		return 0, nil, errors.New("a message of an impossible length")
	}
	body := make([]byte, n-4)
	_, err := io.ReadFull(r, body)
	return head[0], body, err
}
