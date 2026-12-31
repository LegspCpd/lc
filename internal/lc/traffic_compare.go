package lc

import (
	"errors"
	"fmt"
	"io"
	"math/bits"
)

// TrafficComparisonSchema versions an offline, descriptive comparison. It is
// deliberately independent of TrafficReportSchema: existing reports do not
// grow histograms or change their JSON shape because comparison was added.
const TrafficComparisonSchema = "lc-traffic-compare/v1"

const (
	// Small values are kept exact. Larger values fall into floor(log2(v))
	// octaves. This fixed, shared quantization makes distances reproducible
	// across captures, processes and releases without exposing raw samples.
	trafficExactHistogramBins = 2048
	trafficLargestOctave      = 63 // bits.Len64(math.MaxUint64) - 1
	trafficHistogramBins      = trafficExactHistogramBins + trafficLargestOctave - 11 + 1
)

type trafficHistogram struct {
	counts [trafficHistogramBins]uint64
}

func trafficHistogramBin(value uint64) int {
	if value < trafficExactHistogramBins {
		return int(value)
	}
	// For values >= 2048, bits.Len64 is in [12, 64]. Every value in the same
	// power-of-two octave shares one bin.
	return trafficExactHistogramBins + bits.Len64(value) - 12
}

func (h *trafficHistogram) add(value uint64) {
	h.counts[trafficHistogramBin(value)]++
}

func (h *trafficHistogram) total() uint64 {
	var total uint64
	for _, count := range h.counts {
		total += count
	}
	return total
}

type trafficSamples struct {
	wireLength      trafficHistogram
	payloadLength   trafficHistogram
	interPacketGaps trafficHistogram
}

// TrafficHistogramDistance summarizes two nonnegative sample distributions
// after quantization into shared bins. TotalVariation is one half of the sum
// of absolute probability differences: zero for identical proportions and one
// for disjoint supports. It is nil when either side has no samples.
type TrafficHistogramDistance struct {
	BaselineSamples  uint64   `json:"baseline_samples"`
	CandidateSamples uint64   `json:"candidate_samples"`
	TotalVariation   *float64 `json:"total_variation,omitempty"`
}

// TrafficComparison is an offline comparison of packet-length
// and per-unidirectional-flow gap histograms in two classic pcap or pcapng files. It is a
// descriptive diagnostic, not a classifier, hypothesis test, similarity
// threshold or proof that a capture is indistinguishable from another.
type TrafficComparison struct {
	Schema          string                   `json:"schema"`
	Baseline        TrafficCaptureStats      `json:"baseline"`
	Candidate       TrafficCaptureStats      `json:"candidate"`
	WireLength      TrafficHistogramDistance `json:"wire_length"`
	PayloadLength   TrafficHistogramDistance `json:"payload_length"`
	InterPacketGaps TrafficHistogramDistance `json:"inter_packet_gaps_ns"`
}

func compareTrafficHistograms(baseline, candidate *trafficHistogram) TrafficHistogramDistance {
	result := TrafficHistogramDistance{
		BaselineSamples:  baseline.total(),
		CandidateSamples: candidate.total(),
	}
	if result.BaselineSamples == 0 || result.CandidateSamples == 0 {
		return result
	}

	// Compute the numerator in integer counts. With at most ten million
	// samples per side, each product and the sum fit comfortably in uint64.
	var difference uint64
	for i := range baseline.counts {
		a := baseline.counts[i] * result.CandidateSamples
		b := candidate.counts[i] * result.BaselineSamples
		if a >= b {
			difference += a - b
		} else {
			difference += b - a
		}
	}
	denominator := 2 * float64(result.BaselineSamples) * float64(result.CandidateSamples)
	distance := float64(difference) / denominator
	result.TotalVariation = &distance
	return result
}

func newTrafficComparison(baseline, candidate TrafficReport, baselineSamples, candidateSamples trafficSamples) TrafficComparison {
	return TrafficComparison{
		Schema:          TrafficComparisonSchema,
		Baseline:        baseline.Capture,
		Candidate:       candidate.Capture,
		WireLength:      compareTrafficHistograms(&baselineSamples.wireLength, &candidateSamples.wireLength),
		PayloadLength:   compareTrafficHistograms(&baselineSamples.payloadLength, &candidateSamples.payloadLength),
		InterPacketGaps: compareTrafficHistograms(&baselineSamples.interPacketGaps, &candidateSamples.interPacketGaps),
	}
}

func analyzeTrafficForComparison(r io.Reader, label string, options TrafficReportOptions) (TrafficReport, trafficSamples, error) {
	var samples trafficSamples
	options.samples = &samples
	report, err := AnalyzePCAP(r, options)
	if err != nil {
		return TrafficReport{}, trafficSamples{}, fmt.Errorf("%s: %w", label, err)
	}
	return report, samples, nil
}

// CompareTrafficFiles reads two classic pcap or pcapng files sequentially and returns
// only aggregate metadata. Each side may also be a gzip-compressed capture; the
// compression is detected from file contents and bounded while decompressing.
// Both sides use the same packet/flow limits and bin definitions. Files are
// never modified, transmitted or executed.
func CompareTrafficFiles(baselinePath, candidatePath string, options TrafficReportOptions) (TrafficComparison, error) {
	if baselinePath == "" || candidatePath == "" {
		return TrafficComparison{}, errors.New("lc traffic compare: baseline and candidate pcap files are required")
	}
	analyzeFile := func(path, label string) (TrafficReport, trafficSamples, error) {
		file, err := openTrafficCaptureFile(path)
		if err != nil {
			return TrafficReport{}, trafficSamples{}, fmt.Errorf("lc traffic compare: open %s capture: %w", label, err)
		}
		defer file.Close()
		return analyzeTrafficForComparison(file, "lc traffic compare: "+label, options)
	}
	baseline, baselineSamples, err := analyzeFile(baselinePath, "baseline")
	if err != nil {
		return TrafficComparison{}, err
	}
	candidate, candidateSamples, err := analyzeFile(candidatePath, "candidate")
	if err != nil {
		return TrafficComparison{}, err
	}
	return newTrafficComparison(baseline, candidate, baselineSamples, candidateSamples), nil
}

// CompareTrafficCaptures is the reader-based form used by callers and tests.
// The two inputs are consumed sequentially. Its result contains only aggregate
// capture statistics, per-metric counts and the three quantized distances.
func CompareTrafficCaptures(baseline, candidate io.Reader, options TrafficReportOptions) (TrafficComparison, error) {
	if baseline == nil || candidate == nil {
		return TrafficComparison{}, errors.New("lc traffic compare: baseline and candidate readers are required")
	}
	baselineReport, baselineSamples, err := analyzeTrafficForComparison(baseline, "lc traffic compare: baseline", options)
	if err != nil {
		return TrafficComparison{}, err
	}
	candidateReport, candidateSamples, err := analyzeTrafficForComparison(candidate, "lc traffic compare: candidate", options)
	if err != nil {
		return TrafficComparison{}, err
	}
	return newTrafficComparison(baselineReport, candidateReport, baselineSamples, candidateSamples), nil
}

func writeTrafficDistance(w io.Writer, name string, metric TrafficHistogramDistance) error {
	if metric.TotalVariation == nil {
		_, err := fmt.Fprintf(w, "%-22s baseline_samples=%d candidate_samples=%d unavailable (one side has no samples)\n", name, metric.BaselineSamples, metric.CandidateSamples)
		return err
	}
	_, err := fmt.Fprintf(w, "%-22s baseline_samples=%d candidate_samples=%d total_variation=%.6f\n", name, metric.BaselineSamples, metric.CandidateSamples, *metric.TotalVariation)
	return err
}

// WriteTrafficComparison prints the human-readable form of the comparison.
// Total variation is descriptive and uncalibrated: this function applies no
// pass/fail threshold and makes no claim about an observer's capabilities.
func WriteTrafficComparison(w io.Writer, comparison TrafficComparison) error {
	if w == nil {
		return errors.New("lc traffic compare: nil output writer")
	}
	if _, err := fmt.Fprintf(w, "Offline traffic metadata comparison (%s)\n", comparison.Schema); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "baseline: analyzed=%d/%d packets ignored=%d truncated=%d fragments=%d\n",
		comparison.Baseline.AnalyzedPackets, comparison.Baseline.Packets,
		comparison.Baseline.IgnoredPackets, comparison.Baseline.TruncatedPackets, comparison.Baseline.FragmentPackets); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "candidate: analyzed=%d/%d packets ignored=%d truncated=%d fragments=%d\n",
		comparison.Candidate.AnalyzedPackets, comparison.Candidate.Packets,
		comparison.Candidate.IgnoredPackets, comparison.Candidate.TruncatedPackets, comparison.Candidate.FragmentPackets); err != nil {
		return err
	}
	if err := writeTrafficDistance(w, "wire_length", comparison.WireLength); err != nil {
		return err
	}
	if err := writeTrafficDistance(w, "payload_length", comparison.PayloadLength); err != nil {
		return err
	}
	if err := writeTrafficDistance(w, "inter_packet_gaps_ns", comparison.InterPacketGaps); err != nil {
		return err
	}
	_, err := fmt.Fprintln(w, "Distances use exact bins below 2048 and shared power-of-two octaves above; gaps are per unidirectional TCP/UDP flow. Lower values mean more similar quantized proportions, not undetectability. Small or unmatched captures can be misleading; no pass/fail threshold is defined.")
	return err
}
