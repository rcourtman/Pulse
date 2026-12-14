package chartapi

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
)

func marshalWorkloadChartsResponse(r WorkloadChartsResponse) ([]byte, error) {
	est := r.Stats.PointCounts.Total*40 +
		(len(r.ChartData)+len(r.DockerData)+len(r.GuestTypes))*64 + 512
	buf := make([]byte, 0, est)
	var outerKeys, innerKeys []string

	buf = append(buf, `{"data":`...)
	var err error
	buf, outerKeys, innerKeys, err = appendChartDataMapJSON(buf, r.ChartData, outerKeys, innerKeys)
	if err != nil {
		return nil, err
	}

	buf = append(buf, `,"dockerData":`...)
	buf, outerKeys, innerKeys, err = appendChartDataMapJSON(buf, r.DockerData, outerKeys, innerKeys)
	if err != nil {
		return nil, err
	}

	buf = append(buf, `,"guestTypes":`...)
	buf, outerKeys, err = appendStringMapJSON(buf, r.GuestTypes, outerKeys)
	if err != nil {
		return nil, err
	}

	buf = append(buf, `,"timestamp":`...)
	buf = strconv.AppendInt(buf, r.Timestamp, 10)

	statsJSON, err := json.Marshal(r.Stats)
	if err != nil {
		return nil, err
	}
	buf = append(buf, `,"stats":`...)
	buf = append(buf, statsJSON...)
	buf = append(buf, '}')
	return buf, nil
}

func appendChartDataMapJSON(
	buf []byte,
	m map[string]VMChartData,
	outerKeys []string,
	innerKeys []string,
) ([]byte, []string, []string, error) {
	if m == nil {
		return append(buf, "null"...), outerKeys, innerKeys, nil
	}
	if len(m) == 0 {
		return append(buf, "{}"...), outerKeys, innerKeys, nil
	}

	outerKeys = outerKeys[:0]
	for k := range m {
		outerKeys = append(outerKeys, k)
	}
	slices.Sort(outerKeys)

	buf = append(buf, '{')
	var err error
	for i, k := range outerKeys {
		if i > 0 {
			buf = append(buf, ',')
		}
		buf, err = appendJSONString(buf, k)
		if err != nil {
			return nil, outerKeys, innerKeys, err
		}
		buf = append(buf, ':')
		buf, innerKeys, err = appendVMChartDataJSON(buf, m[k], innerKeys)
		if err != nil {
			return nil, outerKeys, innerKeys, err
		}
	}
	buf = append(buf, '}')
	return buf, outerKeys, innerKeys, nil
}

func appendVMChartDataJSON(buf []byte, m VMChartData, keys []string) ([]byte, []string, error) {
	if m == nil {
		return append(buf, "null"...), keys, nil
	}
	if len(m) == 0 {
		return append(buf, "{}"...), keys, nil
	}

	keys = keys[:0]
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	buf = append(buf, '{')
	var err error
	for i, k := range keys {
		if i > 0 {
			buf = append(buf, ',')
		}
		buf, err = appendJSONString(buf, k)
		if err != nil {
			return nil, keys, err
		}
		buf = append(buf, ':')
		pts := m[k]
		if pts == nil {
			buf = append(buf, "null"...)
			continue
		}
		buf = append(buf, '[')
		for j, pt := range pts {
			if j > 0 {
				buf = append(buf, ',')
			}
			buf = append(buf, `{"timestamp":`...)
			buf = strconv.AppendInt(buf, pt.Timestamp, 10)
			buf = append(buf, `,"value":`...)
			buf, err = appendJSONFloat64(buf, pt.Value)
			if err != nil {
				return nil, keys, err
			}
			buf = append(buf, '}')
		}
		buf = append(buf, ']')
	}
	buf = append(buf, '}')
	return buf, keys, nil
}

func appendStringMapJSON(buf []byte, m map[string]string, keys []string) ([]byte, []string, error) {
	if m == nil {
		return append(buf, "null"...), keys, nil
	}
	if len(m) == 0 {
		return append(buf, "{}"...), keys, nil
	}

	keys = keys[:0]
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	buf = append(buf, '{')
	var err error
	for i, k := range keys {
		if i > 0 {
			buf = append(buf, ',')
		}
		buf, err = appendJSONString(buf, k)
		if err != nil {
			return nil, keys, err
		}
		buf = append(buf, ':')
		buf, err = appendJSONString(buf, m[k])
		if err != nil {
			return nil, keys, err
		}
	}
	buf = append(buf, '}')
	return buf, keys, nil
}

func appendJSONString(buf []byte, s string) ([]byte, error) {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c >= 0x7f || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			encoded, err := json.Marshal(s)
			if err != nil {
				return nil, err
			}
			return append(buf, encoded...), nil
		}
	}
	buf = append(buf, '"')
	buf = append(buf, s...)
	buf = append(buf, '"')
	return buf, nil
}

func appendJSONFloat64(buf []byte, f float64) ([]byte, error) {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return nil, fmt.Errorf("json: unsupported value: %v", f)
	}
	abs := math.Abs(f)
	fmtByte := byte('f')
	if abs != 0 && (abs < 1e-6 || abs >= 1e21) {
		fmtByte = 'e'
	}
	buf = strconv.AppendFloat(buf, f, fmtByte, -1, 64)
	if fmtByte == 'e' {
		n := len(buf)
		if n >= 4 && buf[n-4] == 'e' && buf[n-3] == '-' && buf[n-2] == '0' {
			buf[n-2] = buf[n-1]
			buf = buf[:n-1]
		}
	}
	return buf, nil
}
