package lc

import (
	"errors"
	"io"
	"sync/atomic"
)

// ErrPayloadQuota stops a relay whose payload observer refuses further
// transfer. It is an internal backpressure signal, not an LC-1 wire error.
var ErrPayloadQuota = errors.New("payload quota exhausted")

// ErrPayloadPacing reports that a paced write was interrupted or a pacer made
// an invalid grant, usually because the session closed while its payload
// writer was waiting. Like ErrPayloadQuota it never appears on the LC-1 wire.
var ErrPayloadPacing = errors.New("payload pacing interrupted")

// TransportUsage separates LC-1 stream bytes from the application payload
// carried inside them. Record bytes include the authenticated handshake,
// record framing and padding, control frames and cover traffic. Outer HTTP/2
// DATA, WebSocket, gRPC message, HTTP Upgrade and QUIC stream framing, plus
// transport security overhead, are not included. Active sessions are a live
// snapshot; byte counters are cumulative for the lifetime of the relay
// process.
type TransportUsage struct {
	Mode            string `json:"mode"`
	Active          int64  `json:"active"`
	Accepted        uint64 `json:"accepted"`
	RecordRxBytes   uint64 `json:"record_rx_bytes"`
	RecordTxBytes   uint64 `json:"record_tx_bytes"`
	PayloadRxBytes  uint64 `json:"payload_rx_bytes"`
	PayloadTxBytes  uint64 `json:"payload_tx_bytes"`
	OverheadRxBytes uint64 `json:"overhead_rx_bytes"`
	OverheadTxBytes uint64 `json:"overhead_tx_bytes"`
}

type transportUsage struct {
	active    atomic.Int64
	accepted  atomic.Uint64
	recordRx  atomic.Uint64
	recordTx  atomic.Uint64
	payloadRx atomic.Uint64
	payloadTx atomic.Uint64
}

// transportSession is one admitted session's contribution to the counters.
// It is registered once admission succeeds and archived once the relay has
// drained, so rejected or failed handshakes never inflate usage.
type transportSession struct {
	clientID  string
	mode      string
	carrier   *countingReadWriteCloser
	onPayload func(string, uint64) bool
	onPace    func(string, uint64, bool, <-chan struct{}) (uint64, error)
	// done is the owning session's closed channel. It releases a paced writer
	// even though that writer has not yet entered the underlying transport.
	done      <-chan struct{}
	payloadRx atomic.Uint64
	payloadTx atomic.Uint64
	finished  atomic.Bool
}

// addPayload accounts for bytes actually delivered to the socket or LC stream.
// The optional observer runs after the counter update so a snapshot can never
// show the extra payload without its record overhead. A refusal revokes the
// session; the last admitted Write may already have crossed the soft ceiling.
func (ts *transportSession) addPayload(counter *atomic.Uint64, n uint64) error {
	if n == 0 {
		return nil
	}
	counter.Add(n)
	if ts.onPayload != nil && !ts.onPayload(ts.clientID, n) {
		return ErrPayloadQuota
	}
	return nil
}

// payloadWriter counts only bytes accepted by the LC stream. A separate
// reader wrapper prevents io.Copy from bypassing the writer via ReadFrom or
// WriteTo optimisations on the underlying net.Conn.
type payloadWriter struct {
	dst     io.Writer
	counter *atomic.Uint64
	session *transportSession
	// cancel is the owning stream's Done channel on relay data paths. A reset
	// of one multiplexed stream must release its paced writer without closing
	// unrelated streams on the same session.
	cancel <-chan struct{}
}

func (w payloadWriter) Write(p []byte) (int, error) {
	if w.session.onPace == nil {
		return w.writeAccepted(p)
	}
	cancel := w.cancel
	if cancel == nil {
		cancel = w.session.done
	}
	written := 0
	for written < len(p) {
		grant, paceErr := w.session.onPace(w.session.clientID, uint64(len(p)-written), false, cancel)
		if paceErr != nil {
			return written, paceErr
		}
		if grant == 0 || grant > uint64(len(p)-written) {
			return written, ErrPayloadPacing
		}
		n, err := w.writeAccepted(p[written : written+int(grant)])
		written += n
		if err != nil {
			return written, err
		}
		if n != int(grant) {
			return written, io.ErrShortWrite
		}
	}
	return written, nil
}

func (w payloadWriter) writeAccepted(p []byte) (int, error) {
	n, err := w.dst.Write(p)
	if n > 0 {
		if quotaErr := w.session.addPayload(w.counter, uint64(n)); quotaErr != nil && err == nil {
			err = quotaErr
		}
	}
	return n, err
}

type payloadReader struct {
	src io.Reader
}

func (r payloadReader) Read(p []byte) (int, error) { return r.src.Read(p) }

func copyPayload(dst io.Writer, src io.Reader, session *transportSession, counter *atomic.Uint64, cancel <-chan struct{}) (int64, error) {
	return io.Copy(payloadWriter{dst: dst, counter: counter, session: session, cancel: cancel}, payloadReader{src: src})
}

func usageOverhead(record, payload uint64) uint64 {
	if payload >= record {
		return 0
	}
	return record - payload
}

func (s *Server) beginTransport(mode, clientID string, carrier *countingReadWriteCloser) *transportSession {
	ts := &transportSession{clientID: clientID, mode: mode, carrier: carrier}
	s.usageMu.Lock()
	defer s.usageMu.Unlock()
	u := s.usage[mode]
	if u == nil {
		u = &transportUsage{}
		s.usage[mode] = u
	}
	if s.clientUsage == nil {
		s.clientUsage = make(map[string]map[string]*transportUsage)
	}
	if s.clientUsage[clientID] == nil {
		s.clientUsage[clientID] = make(map[string]*transportUsage)
	}
	cu := s.clientUsage[clientID][mode]
	if cu == nil {
		cu = &transportUsage{}
		s.clientUsage[clientID][mode] = cu
	}
	u.active.Add(1)
	u.accepted.Add(1)
	cu.active.Add(1)
	cu.accepted.Add(1)
	if s.liveTransports == nil {
		s.liveTransports = make(map[*transportSession]struct{})
	}
	s.liveTransports[ts] = struct{}{}
	return ts
}

func (s *Server) finishTransport(ts *transportSession) {
	if ts == nil || !ts.finished.CompareAndSwap(false, true) {
		return
	}
	recordRx := ts.carrier.rx.Load()
	recordTx := ts.carrier.tx.Load()
	payloadRx := ts.payloadRx.Load()
	payloadTx := ts.payloadTx.Load()
	s.usageMu.Lock()
	defer s.usageMu.Unlock()
	delete(s.liveTransports, ts)
	u := s.usage[ts.mode]
	u.active.Add(-1)
	u.recordRx.Add(recordRx)
	u.recordTx.Add(recordTx)
	u.payloadRx.Add(payloadRx)
	u.payloadTx.Add(payloadTx)
	cu := s.clientUsage[ts.clientID][ts.mode]
	cu.active.Add(-1)
	cu.recordRx.Add(recordRx)
	cu.recordTx.Add(recordTx)
	cu.payloadRx.Add(payloadRx)
	cu.payloadTx.Add(payloadTx)
}

// usageLocked combines archived totals with sessions still in flight. When
// clientID is non-empty only that client's live sessions contribute. The
// caller holds s.usageMu.
func (s *Server) usageLocked(mode string, u *transportUsage, clientID string) TransportUsage {
	out := TransportUsage{Mode: mode}
	if u != nil {
		out.Active = u.active.Load()
		out.Accepted = u.accepted.Load()
		out.RecordRxBytes = u.recordRx.Load()
		out.RecordTxBytes = u.recordTx.Load()
		out.PayloadRxBytes = u.payloadRx.Load()
		out.PayloadTxBytes = u.payloadTx.Load()
	}
	for ts := range s.liveTransports {
		if ts.mode != mode || (clientID != "" && ts.clientID != clientID) {
			continue
		}
		// Sample record bytes before payload bytes. On the write path record
		// accounting happens first, so a concurrent snapshot cannot attribute
		// an in-flight payload byte without its enclosing record bytes.
		out.RecordRxBytes += ts.carrier.rx.Load()
		out.RecordTxBytes += ts.carrier.tx.Load()
		out.PayloadRxBytes += ts.payloadRx.Load()
		out.PayloadTxBytes += ts.payloadTx.Load()
	}
	out.OverheadRxBytes = usageOverhead(out.RecordRxBytes, out.PayloadRxBytes)
	out.OverheadTxBytes = usageOverhead(out.RecordTxBytes, out.PayloadTxBytes)
	return out
}

// TransportUsage returns a stable snapshot of relay-wide counters in
// transportModes order. Legacy observer totals remain a separate API and keep
// their original record-boundary meaning.
func (s *Server) TransportUsage() []TransportUsage {
	s.usageMu.Lock()
	defer s.usageMu.Unlock()
	out := make([]TransportUsage, 0, len(transportModes))
	for _, mode := range transportModes {
		out = append(out, s.usageLocked(mode, s.usage[mode], ""))
	}
	return out
}

// ClientTransportUsage returns the same fixed five-row snapshot scoped to an
// authenticated client identity. Unknown and offline clients get zero rows.
func (s *Server) ClientTransportUsage(clientID string) []TransportUsage {
	s.usageMu.Lock()
	defer s.usageMu.Unlock()
	out := make([]TransportUsage, 0, len(transportModes))
	rows := s.clientUsage[clientID]
	for _, mode := range transportModes {
		out = append(out, s.usageLocked(mode, rows[mode], clientID))
	}
	return out
}
