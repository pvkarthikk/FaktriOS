package fedtransport

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	fedseam "github.com/pvkarthikk/FaktriOS/internal/seams/federation"
)

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

func wsAcceptKey(clientKey string) string {
	h := sha1.New()
	h.Write([]byte(strings.TrimSpace(clientKey) + wsGUID))
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

func writeWSFrame(w io.Writer, opcode byte, payload []byte, masked bool) error {
	var hdr [14]byte
	hdr[0] = 0x80 | opcode
	n := 2
	plen := len(payload)
	maskBit := byte(0)
	if masked {
		maskBit = 0x80
	}
	switch {
	case plen < 126:
		hdr[1] = maskBit | byte(plen)
	case plen < 65536:
		hdr[1] = maskBit | 126
		binary.BigEndian.PutUint16(hdr[2:4], uint16(plen))
		n = 4
	default:
		hdr[1] = maskBit | 127
		binary.BigEndian.PutUint64(hdr[2:10], uint64(plen))
		n = 10
	}
	if !masked {
		if _, err := w.Write(hdr[:n]); err != nil {
			return err
		}
		_, err := w.Write(payload)
		return err
	}
	var maskKey [4]byte
	_, _ = rand.Read(maskKey[:])
	copy(hdr[n:n+4], maskKey[:])
	n += 4
	maskedPayload := make([]byte, plen)
	for i := 0; i < plen; i++ {
		maskedPayload[i] = payload[i] ^ maskKey[i%4]
	}
	if _, err := w.Write(hdr[:n]); err != nil {
		return err
	}
	_, err := w.Write(maskedPayload)
	return err
}

func writeWSClose(w io.Writer, code int, reason string, masked bool) error {
	payload := make([]byte, 2+len(reason))
	binary.BigEndian.PutUint16(payload[:2], uint16(code))
	copy(payload[2:], reason)
	return writeWSFrame(w, 0x8, payload, masked)
}

func readWSFrame(r io.Reader) (opcode byte, payload []byte, err error) {
	var hdr [2]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	opcode = hdr[0] & 0x0f
	masked := hdr[1]&0x80 != 0
	plen := uint64(hdr[1] & 0x7f)
	switch plen {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return 0, nil, err
		}
		plen = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return 0, nil, err
		}
		plen = binary.BigEndian.Uint64(ext[:])
	}
	if plen > 1<<20 {
		return 0, nil, errors.New("websocket frame exceeds 1 MiB")
	}
	var maskKey [4]byte
	if masked {
		if _, err := io.ReadFull(r, maskKey[:]); err != nil {
			return 0, nil, err
		}
	}
	payload = make([]byte, plen)
	if plen > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return 0, nil, err
		}
		if masked {
			for i := range payload {
				payload[i] ^= maskKey[i%4]
			}
		}
	}
	return opcode, payload, nil
}

// NegotiatePeer performs REST hello/hello_ack negotiation over bootstrap protocol faktri.fed/1
// and persists the highest shared version in remote_peers.protocol (SPEC-09).
func (t *transport) NegotiatePeer(peerID string) (fedseam.HelloAck, error) {
	p, err := t.getPeer(peerID)
	if err != nil || p == nil || p.Endpoint == "" {
		return fedseam.HelloAck{}, fmt.Errorf("peer %q not available", peerID)
	}
	body, _ := json.Marshal(t.localHello())
	req, err := http.NewRequest(http.MethodPost, p.Endpoint+"/v1/federation/hello", bytes.NewReader(body))
	if err != nil {
		return fedseam.HelloAck{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Faktri-Protocol", fedseam.BootstrapProtocol)
	req.Header.Set("X-Faktri-Peer", t.FactoryID())
	resp, err := t.tlsClient(healthTimeout() + 5*time.Second).Do(req)
	if err != nil {
		return fedseam.HelloAck{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUpgradeRequired {
		var errBody struct {
			Error             string   `json:"error"`
			SupportedVersions []string `json:"supported_versions"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&errBody)
		return fedseam.HelloAck{SupportedVersion: errBody.SupportedVersions}, fmt.Errorf("HTTP 426 Upgrade Required: %s", errBody.Error)
	}
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(resp.Body)
		return fedseam.HelloAck{}, fmt.Errorf("hello failed: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var ack fedseam.HelloAck
	if err := json.NewDecoder(resp.Body).Decode(&ack); err != nil {
		return fedseam.HelloAck{}, err
	}
	if db, dErr := t.store.DB(); dErr == nil && ack.ProtocolVersion != "" {
		_, _ = db.Exec(`UPDATE remote_peers SET protocol = ? WHERE peer_id = ?`, ack.ProtocolVersion, peerID)
	}
	return ack, nil
}

// handleStreamWS upgrades GET /v1/federation/stream to RFC 6455 WebSocket, exchanges hello/hello_ack,
// and closes with WS code 4002 when no shared protocol version exists (SPEC-09).
func (t *transport) handleStreamWS(w http.ResponseWriter, r *http.Request) {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		http.Error(w, "expected WebSocket upgrade", http.StatusUpgradeRequired)
		return
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	if key == "" {
		http.Error(w, "missing Sec-WebSocket-Key", http.StatusBadRequest)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "hijacking not supported", http.StatusInternalServerError)
		return
	}
	conn, brw, err := hj.Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))

	resp := fmt.Sprintf("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", wsAcceptKey(key))
	if _, err := brw.WriteString(resp); err != nil {
		return
	}
	if err := brw.Flush(); err != nil {
		return
	}

	op, payload, err := readWSFrame(brw)
	if err != nil || op != 0x1 {
		_ = writeWSClose(conn, fedseam.WSCloseIncompatibleProtocol, "expected hello text frame", false)
		return
	}
	var remote fedseam.Hello
	if err := json.Unmarshal(payload, &remote); err != nil {
		_ = writeWSClose(conn, fedseam.WSCloseIncompatibleProtocol, "invalid hello JSON", false)
		return
	}
	ack, err := fedseam.NegotiateHello(t.localHello(), remote)
	if err != nil {
		_ = writeWSClose(conn, fedseam.WSCloseIncompatibleProtocol, "incompatible protocol version", false)
		return
	}
	ackBytes, _ := json.Marshal(ack)
	_ = writeWSFrame(conn, 0x1, ackBytes, false)
	_ = writeWSClose(conn, 1000, "negotiated", false)
}

// NegotiateStreamWS opens a TLS WebSocket to endpoint/v1/federation/stream, sends Hello,
// and returns HelloAck or the WebSocket close code (4002 on version mismatch) (SPEC-09).
func (t *transport) NegotiateStreamWS(endpoint string) (fedseam.HelloAck, int, error) {
	addr := strings.TrimPrefix(endpoint, "https://")
	addr = strings.TrimPrefix(addr, "http://")
	if idx := strings.IndexByte(addr, '/'); idx >= 0 {
		addr = addr[:idx]
	}
	var conn net.Conn
	var err error
	if strings.HasPrefix(endpoint, "https://") {
		conn, err = tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", addr, &tls.Config{
			MinVersion:         tls.VersionTLS13,
			InsecureSkipVerify: true,
			NextProtos:         []string{"http/1.1"},
		})
	} else {
		conn, err = net.DialTimeout("tcp", addr, 5*time.Second)
	}
	if err != nil {
		return fedseam.HelloAck{}, 0, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))

	var keyBytes [16]byte
	_, _ = rand.Read(keyBytes[:])
	wsKey := base64.StdEncoding.EncodeToString(keyBytes[:])
	host := addr
	req := fmt.Sprintf("GET /v1/federation/stream HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\nX-Faktri-Protocol: %s\r\n\r\n",
		host, wsKey, fedseam.BootstrapProtocol)
	if _, err := io.WriteString(conn, req); err != nil {
		return fedseam.HelloAck{}, 0, err
	}
	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		return fedseam.HelloAck{}, 0, err
	}
	if !strings.Contains(statusLine, "101") {
		return fedseam.HelloAck{}, 0, fmt.Errorf("websocket upgrade rejected: %s", strings.TrimSpace(statusLine))
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return fedseam.HelloAck{}, 0, err
		}
		if line == "\r\n" || line == "\n" {
			break
		}
	}
	helloBytes, _ := json.Marshal(t.localHello())
	if err := writeWSFrame(conn, 0x1, helloBytes, true); err != nil {
		return fedseam.HelloAck{}, 0, err
	}
	op, payload, err := readWSFrame(br)
	if err != nil {
		return fedseam.HelloAck{}, 0, err
	}
	if op == 0x8 {
		code := 0
		reason := ""
		if len(payload) >= 2 {
			code = int(binary.BigEndian.Uint16(payload[:2]))
			reason = string(payload[2:])
		}
		return fedseam.HelloAck{}, code, fmt.Errorf("websocket closed with code %d: %s", code, reason)
	}
	var ack fedseam.HelloAck
	if err := json.Unmarshal(payload, &ack); err != nil {
		return fedseam.HelloAck{}, 0, err
	}
	return ack, 1000, nil
}
