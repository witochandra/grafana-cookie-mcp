package prom

import (
	"encoding/json"
	"fmt"
	"strconv"
)

// ResultType is the discriminator on the Prometheus API's data.resultType
// field.
type ResultType string

const (
	ResultVector ResultType = "vector"
	ResultMatrix ResultType = "matrix"
	ResultScalar ResultType = "scalar"
	ResultString ResultType = "string"
)

// Sample is one (timestamp, value) point. Timestamp is a Unix second value
// with fractional precision, matching Prometheus' own JSON wire format.
type Sample struct {
	Time  float64
	Value float64
}

// UnmarshalJSON parses Prometheus' [<ts>, "<value>"] tuple. The value is
// always a string in the wire format (so NaN/+Inf survive round-trips).
func (s *Sample) UnmarshalJSON(data []byte) error {
	var raw [2]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("prom sample: %w", err)
	}
	if err := json.Unmarshal(raw[0], &s.Time); err != nil {
		return fmt.Errorf("prom sample timestamp: %w", err)
	}
	var vs string
	if err := json.Unmarshal(raw[1], &vs); err != nil {
		return fmt.Errorf("prom sample value: %w", err)
	}
	v, err := strconv.ParseFloat(vs, 64)
	if err != nil {
		return fmt.Errorf("prom sample value %q: %w", vs, err)
	}
	s.Value = v
	return nil
}

// Series is one labeled time-series: its labels plus either a single sample
// (vector) or a slice of samples (matrix).
type Series struct {
	Metric  map[string]string
	Value   Sample   // populated for vector results
	Samples []Sample // populated for matrix results
}

// QueryResult is the union of result shapes Prometheus returns from /query
// and /query_range. Type selects which fields are meaningful.
type QueryResult struct {
	Type ResultType

	Vector []Series
	Matrix []Series

	Scalar Sample
	String string

	Warnings []string
}

// envelope is the outer shape of every Prometheus v1 API response.
type envelope struct {
	Status    string          `json:"status"`
	Data      json.RawMessage `json:"data"`
	ErrorType string          `json:"errorType,omitempty"`
	Error     string          `json:"error,omitempty"`
	Warnings  []string        `json:"warnings,omitempty"`
}

type queryData struct {
	ResultType ResultType      `json:"resultType"`
	Result     json.RawMessage `json:"result"`
}

type vectorSeries struct {
	Metric map[string]string `json:"metric"`
	Value  Sample            `json:"value"`
}

type matrixSeries struct {
	Metric map[string]string `json:"metric"`
	Values []Sample          `json:"values"`
}

func parseQueryResult(data []byte, warnings []string) (QueryResult, error) {
	var qd queryData
	if err := json.Unmarshal(data, &qd); err != nil {
		return QueryResult{}, fmt.Errorf("prom data: %w", err)
	}
	out := QueryResult{Type: qd.ResultType, Warnings: warnings}

	switch qd.ResultType {
	case ResultVector:
		var rows []vectorSeries
		if err := json.Unmarshal(qd.Result, &rows); err != nil {
			return QueryResult{}, fmt.Errorf("prom vector: %w", err)
		}
		out.Vector = make([]Series, len(rows))
		for i, r := range rows {
			out.Vector[i] = Series{Metric: r.Metric, Value: r.Value}
		}
	case ResultMatrix:
		var rows []matrixSeries
		if err := json.Unmarshal(qd.Result, &rows); err != nil {
			return QueryResult{}, fmt.Errorf("prom matrix: %w", err)
		}
		out.Matrix = make([]Series, len(rows))
		for i, r := range rows {
			out.Matrix[i] = Series{Metric: r.Metric, Samples: r.Values}
		}
	case ResultScalar:
		var s Sample
		if err := json.Unmarshal(qd.Result, &s); err != nil {
			return QueryResult{}, fmt.Errorf("prom scalar: %w", err)
		}
		out.Scalar = s
	case ResultString:
		var raw [2]json.RawMessage
		if err := json.Unmarshal(qd.Result, &raw); err != nil {
			return QueryResult{}, fmt.Errorf("prom string: %w", err)
		}
		var ts float64
		if err := json.Unmarshal(raw[0], &ts); err != nil {
			return QueryResult{}, fmt.Errorf("prom string ts: %w", err)
		}
		var sv string
		if err := json.Unmarshal(raw[1], &sv); err != nil {
			return QueryResult{}, fmt.Errorf("prom string val: %w", err)
		}
		out.String = sv
		out.Scalar = Sample{Time: ts}
	default:
		return QueryResult{}, fmt.Errorf("prom: unsupported resultType %q", qd.ResultType)
	}
	return out, nil
}
