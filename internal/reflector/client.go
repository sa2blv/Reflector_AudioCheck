// Package reflector implements a SvxReflector/GeuReflector client
// (protocol V2). The client logs in like a normal SvxLink node, selects a
// talk group and receives/sends OPUS audio over UDP.
package reflector

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strconv"
	"sync"
	"time"
)

// Handler receives reflector events. All calls are made from the client's
// goroutines and must return quickly.
type Handler interface {
	OnConnected(nodes []string)
	OnDisconnected(err error)
	OnTalkerStart(tg uint32, callsign string)
	OnTalkerStop(tg uint32, callsign string)
	OnAudio(packet []byte)
	OnFlush()
}

type Config struct {
	Host     string
	Port     int
	Callsign string
	AuthKey  string
	TG       uint32
	// Extra fields for MsgNodeInfo (shown in the reflector's /status)
	NodeInfo map[string]any
}

const (
	tcpHeartbeatTx = 10 * time.Second
	tcpHeartbeatRx = 20 * time.Second
	udpHeartbeatTx = 15 * time.Second
	udpHeartbeatRx = 60 * time.Second
	dialTimeout    = 10 * time.Second
	minBackoff     = 2 * time.Second
	maxBackoff     = 60 * time.Second
)

type Status struct {
	Connected  bool      `json:"connected"`
	Host       string    `json:"host"`
	Callsign   string    `json:"callsign"`
	TG         uint32    `json:"tg"`
	ClientID   uint16    `json:"client_id"`
	Since      time.Time `json:"since,omitempty"`
	LastError  string    `json:"last_error,omitempty"`
	Reconnects int       `json:"reconnects"`
}

type Client struct {
	cfg     Config
	handler Handler

	mu        sync.Mutex
	tcp       net.Conn
	udp       *net.UDPConn
	clientID  uint16
	udpSeq    uint16
	lastUdpTx time.Time
	status    Status
}

func New(cfg Config, h Handler) *Client {
	return &Client{
		cfg:     cfg,
		handler: h,
		status: Status{
			Host:     net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
			Callsign: cfg.Callsign,
			TG:       cfg.TG,
		},
	}
}

func (c *Client) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

// Run connects and automatically reconnects on errors until ctx is done.
func (c *Client) Run(ctx context.Context) {
	backoff := minBackoff
	for ctx.Err() == nil {
		start := time.Now()
		err := c.session(ctx)
		if ctx.Err() != nil {
			return
		}
		c.mu.Lock()
		c.status.Connected = false
		c.status.LastError = errString(err)
		c.status.Reconnects++
		c.mu.Unlock()
		c.handler.OnDisconnected(err)
		log.Printf("reflector: connection closed: %v", err)

		if time.Since(start) > 2*maxBackoff {
			backoff = minBackoff
		}
		log.Printf("reflector: reconnecting in %s", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

type frame struct {
	data []byte
	err  error
}

func (c *Client) session(ctx context.Context) error {
	addr := net.JoinHostPort(c.cfg.Host, strconv.Itoa(c.cfg.Port))
	d := net.Dialer{Timeout: dialTimeout}
	tcp, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	defer tcp.Close()
	log.Printf("reflector: TCP connected to %s", addr)

	c.mu.Lock()
	c.tcp = tcp
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.tcp = nil
		if c.udp != nil {
			c.udp.Close()
			c.udp = nil
		}
		c.mu.Unlock()
	}()

	sessCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		<-sessCtx.Done()
		tcp.Close()
	}()

	frames := make(chan frame, 16)
	go readFrames(sessCtx, tcp, frames)

	pv := newMsg(msgProtoVer)
	pv.u16(protoMajor)
	pv.u16(protoMinor)
	if err := c.sendTCP(pv); err != nil {
		return err
	}

	udpErr := make(chan error, 1)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	lastTcpRx := time.Now()
	lastTcpTx := time.Now()
	lastUdpRx := time.Now()
	udpRx := make(chan struct{}, 64)
	authenticated := false

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()

		case err := <-udpErr:
			return fmt.Errorf("UDP: %w", err)

		case <-udpRx:
			lastUdpRx = time.Now()

		case f := <-frames:
			if f.err != nil {
				return f.err
			}
			lastTcpRx = time.Now()
			done, err := c.handleFrame(sessCtx, f.data, &authenticated,
				tcp, udpRx, udpErr)
			if err != nil {
				return err
			}
			if done {
				lastUdpRx = time.Now()
			}

		case now := <-ticker.C:
			if now.Sub(lastTcpRx) > tcpHeartbeatRx {
				return errors.New("TCP heartbeat timeout")
			}
			if now.Sub(lastTcpTx) >= tcpHeartbeatTx {
				if err := c.sendTCP(newMsg(msgHeartbeat)); err != nil {
					return err
				}
				lastTcpTx = now
			}
			if !authenticated {
				continue
			}
			if now.Sub(lastUdpRx) > udpHeartbeatRx {
				return errors.New("UDP heartbeat timeout")
			}
			c.mu.Lock()
			needHb := now.Sub(c.lastUdpTx) >= udpHeartbeatTx
			c.mu.Unlock()
			if needHb {
				if err := c.sendUDP(newMsgUDP(udpHeartbeat)); err != nil {
					return err
				}
			}
		}
	}
}

// handleFrame processes one TCP message. Returns true when the UDP
// connection has just been set up.
func (c *Client) handleFrame(ctx context.Context, data []byte,
	authenticated *bool, tcp net.Conn,
	udpRx chan<- struct{}, udpErr chan<- error) (bool, error) {

	r := &reader{b: data}
	typ := r.u16()
	if r.err != nil {
		return false, errors.New("empty TCP message")
	}

	switch typ {
	case msgHeartbeat:

	case msgProtoVerDowngrade:
		major, minor := r.u16(), r.u16()
		return false, fmt.Errorf("reflector requests protocol %d.%d", major, minor)

	case msgAuthChallenge:
		challenge := r.bytes()
		if r.err != nil || len(challenge) != 20 {
			return false, errors.New("invalid auth challenge")
		}
		mac := hmac.New(sha1.New, []byte(c.cfg.AuthKey))
		mac.Write(challenge)
		resp := newMsg(msgAuthResponse)
		resp.str(c.cfg.Callsign)
		resp.bytes(mac.Sum(nil))
		return false, c.sendTCP(resp)

	case msgAuthOk:
		log.Printf("reflector: logged in as %s", c.cfg.Callsign)

	case msgError:
		msg := r.str()
		return false, fmt.Errorf("reflector error: %s", msg)

	case msgServerInfo:
		_ = r.u16() // reserved
		id := r.u16()
		nodes := r.strs()
		codecs := r.strs()
		if r.err != nil {
			return false, errors.New("invalid ServerInfo")
		}
		log.Printf("reflector: client id %d, codecs %v, %d nodes connected",
			id, codecs, len(nodes))

		if err := c.setupUDP(ctx, tcp, id, udpRx, udpErr); err != nil {
			return false, err
		}

		info := map[string]any{
			"sw":    "GeuReflector-AudioCheck",
			"swVer": "1.0",
		}
		for k, v := range c.cfg.NodeInfo {
			info[k] = v
		}
		js, _ := json.Marshal(info)
		ni := newMsg(msgNodeInfo)
		ni.str(string(js))
		if err := c.sendTCP(ni); err != nil {
			return false, err
		}

		sel := newMsg(msgSelectTG)
		sel.u32(c.cfg.TG)
		if err := c.sendTCP(sel); err != nil {
			return false, err
		}
		if err := c.sendUDP(newMsgUDP(udpHeartbeat)); err != nil {
			return false, err
		}
		log.Printf("reflector: selected TG %d", c.cfg.TG)

		*authenticated = true
		c.mu.Lock()
		c.status.Connected = true
		c.status.ClientID = id
		c.status.Since = time.Now()
		c.status.LastError = ""
		c.mu.Unlock()
		c.handler.OnConnected(nodes)
		return true, nil

	case msgTalkerStart:
		tg := r.u32()
		cs := r.str()
		if r.err == nil {
			c.handler.OnTalkerStart(tg, cs)
		}

	case msgTalkerStop:
		tg := r.u32()
		cs := r.str()
		if r.err == nil {
			c.handler.OnTalkerStop(tg, cs)
		}

	case msgRequestQsy:
		// AudioCheck always stays on its own talk group.

	default:
		// NodeList, NodeJoined, NodeLeft etc. are not needed.
	}
	return false, nil
}

func (c *Client) setupUDP(ctx context.Context, tcp net.Conn, id uint16,
	udpRx chan<- struct{}, udpErr chan<- error) error {

	// The reflector checks that UDP comes from the same IP as TCP.
	remote := tcp.RemoteAddr().(*net.TCPAddr)
	raddr := &net.UDPAddr{IP: remote.IP, Port: c.cfg.Port}
	udp, err := net.DialUDP("udp", nil, raddr)
	if err != nil {
		return err
	}

	c.mu.Lock()
	c.udp = udp
	c.clientID = id
	c.udpSeq = 0
	c.mu.Unlock()

	go func() {
		buf := make([]byte, 2048)
		for {
			n, err := udp.Read(buf)
			if err != nil {
				if ctx.Err() == nil {
					select {
					case udpErr <- err:
					default:
					}
				}
				return
			}
			select {
			case udpRx <- struct{}{}:
			default:
			}
			c.handleUDP(buf[:n])
		}
	}()
	return nil
}

func (c *Client) handleUDP(data []byte) {
	// V2 header: type, client id, sequence number
	r := &reader{b: data}
	typ := r.u16()
	_ = r.u16()
	_ = r.u16()
	if r.err != nil {
		return
	}
	switch typ {
	case udpAudio:
		pkt := r.bytes()
		if r.err == nil && len(pkt) > 0 {
			c.handler.OnAudio(pkt)
		}
	case udpFlushSamples:
		c.handler.OnFlush()
		_ = c.sendUDP(newMsgUDP(udpAllSamplesFlushed))
	}
}

// SendAudio sends one OPUS packet on the selected talk group.
func (c *Client) SendAudio(packet []byte) error {
	m := newMsgUDP(udpAudio)
	m.bytes(packet)
	return c.sendUDP(m)
}

// SendFlush ends a transmission (talker stop).
func (c *Client) SendFlush() error {
	return c.sendUDP(newMsgUDP(udpFlushSamples))
}

// udpMsg collects the payload; the header is added in sendUDP.
type udpMsg struct {
	typ uint16
	writer
}

func newMsgUDP(typ uint16) *udpMsg { return &udpMsg{typ: typ} }

func (c *Client) sendUDP(m *udpMsg) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.udp == nil {
		return errors.New("not connected")
	}
	buf := make([]byte, 6, 6+len(m.b))
	binary.BigEndian.PutUint16(buf[0:], m.typ)
	binary.BigEndian.PutUint16(buf[2:], c.clientID)
	binary.BigEndian.PutUint16(buf[4:], c.udpSeq)
	buf = append(buf, m.b...)
	c.udpSeq++
	c.lastUdpTx = time.Now()
	_, err := c.udp.Write(buf)
	return err
}

func (c *Client) sendTCP(w *writer) error {
	c.mu.Lock()
	tcp := c.tcp
	c.mu.Unlock()
	if tcp == nil {
		return errors.New("not connected")
	}
	buf := make([]byte, 4, 4+len(w.b))
	binary.BigEndian.PutUint32(buf, uint32(len(w.b)))
	buf = append(buf, w.b...)
	_ = tcp.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := tcp.Write(buf)
	return err
}

func readFrames(ctx context.Context, conn net.Conn, out chan<- frame) {
	br := bufio.NewReader(conn)
	var hdr [4]byte
	send := func(f frame) bool {
		select {
		case out <- f:
			return f.err == nil
		case <-ctx.Done():
			return false
		}
	}
	for {
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			send(frame{err: err})
			return
		}
		size := binary.BigEndian.Uint32(hdr[:])
		if size == 0 || size > maxFrameSize {
			send(frame{err: fmt.Errorf("invalid frame size %d", size)})
			return
		}
		data := make([]byte, size)
		if _, err := io.ReadFull(br, data); err != nil {
			send(frame{err: err})
			return
		}
		if !send(frame{data: data}) {
			return
		}
	}
}
