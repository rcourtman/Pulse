package proxmox

import (
	"bytes"
	"encoding/json"
	"time"
)

// IOCounterPresence distinguishes explicit zero counters from fields omitted
// by a Proxmox endpoint or permission-limited response.
type IOCounterPresence struct {
	Explicit   bool
	DiskRead   bool
	DiskWrite  bool
	NetworkIn  bool
	NetworkOut bool
}

// Effective keeps manually constructed fixtures and older producers
// compatible while decoded API responses retain exact field presence.
func (p IOCounterPresence) Effective() IOCounterPresence {
	if p.Explicit {
		return p
	}
	return IOCounterPresence{
		Explicit:   true,
		DiskRead:   true,
		DiskWrite:  true,
		NetworkIn:  true,
		NetworkOut: true,
	}
}

func counterPresence(raw map[string]json.RawMessage) IOCounterPresence {
	return IOCounterPresence{
		Explicit:   true,
		DiskRead:   jsonFieldPresent(raw, "diskread"),
		DiskWrite:  jsonFieldPresent(raw, "diskwrite"),
		NetworkIn:  jsonFieldPresent(raw, "netin"),
		NetworkOut: jsonFieldPresent(raw, "netout"),
	}
}

func jsonFieldPresent(raw map[string]json.RawMessage, key string) bool {
	value, ok := raw[key]
	return ok && !bytes.Equal(bytes.TrimSpace(value), []byte("null"))
}

func decodeWithCounterPresence(data []byte, decode func([]byte, IOCounterPresence) error) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	return decode(data, counterPresence(raw))
}

// zeroFlooredUint reads a guest's memory or swap usage, or its uptime. Proxmox
// subtracts two cgroup files read one after the other (memory.current less the
// file cache; on cgroup v1, memory+swap less memory), so a nearly idle guest
// can briefly report a small negative number. That is no usage, not a broken
// inventory.
// Container uptime has the same gap: the host's uptime is read before the
// container's start time, so one restarted in between is negative.
type zeroFlooredUint uint64

func (u *zeroFlooredUint) UnmarshalJSON(data []byte) error {
	if bytes.HasPrefix(data, []byte("-")) {
		var value int64
		if err := json.Unmarshal(data, &value); err != nil {
			return err
		}
		*u = 0
		return nil
	}
	return json.Unmarshal(data, (*uint64)(u))
}

func (v *VM) UnmarshalJSON(data []byte) error {
	return decodeWithCounterPresence(data, v.unmarshalWithKnownCounters)
}

func (v *VM) unmarshalWithKnownCounters(data []byte, presence IOCounterPresence) error {
	type alias VM
	var decoded struct {
		alias
		Mem zeroFlooredUint `json:"mem"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	decoded.IOCounters = presence
	*v = VM(decoded.alias)
	v.Mem = uint64(decoded.Mem)
	return nil
}

func (c *Container) UnmarshalJSON(data []byte) error {
	return decodeWithCounterPresence(data, c.unmarshalWithKnownCounters)
}

func (c *Container) unmarshalWithKnownCounters(data []byte, presence IOCounterPresence) error {
	type alias Container
	var decoded struct {
		alias
		CPUs   cpuCount        `json:"cpus"`
		Mem    zeroFlooredUint `json:"mem"`
		Swap   zeroFlooredUint `json:"swap"`
		Uptime zeroFlooredUint `json:"uptime"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	decoded.IOCounters = presence
	*c = Container(decoded.alias)
	c.CPUs = FlexInt(decoded.CPUs)
	c.Mem = uint64(decoded.Mem)
	c.Swap = uint64(decoded.Swap)
	c.Uptime = uint64(decoded.Uptime)
	return nil
}

func (r *ClusterResource) UnmarshalJSON(data []byte) error {
	return decodeWithCounterPresence(data, r.unmarshalWithKnownCounters)
}

func (r *ClusterResource) unmarshalWithKnownCounters(data []byte, presence IOCounterPresence) error {
	type alias ClusterResource
	var decoded struct {
		alias
		MaxCPU cpuCount        `json:"maxcpu"`
		Mem    zeroFlooredUint `json:"mem"`
		Uptime zeroFlooredUint `json:"uptime"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	decoded.IOCounters = presence
	*r = ClusterResource(decoded.alias)
	r.MaxCPU = int(decoded.MaxCPU)
	r.Mem = uint64(decoded.Mem)
	r.Uptime = uint64(decoded.Uptime)
	return nil
}

func (s *VMStatus) UnmarshalJSON(data []byte) error {
	return decodeWithCounterPresence(data, s.unmarshalWithKnownCounters)
}

func (s *VMStatus) unmarshalWithKnownCounters(data []byte, presence IOCounterPresence) error {
	type alias VMStatus
	var decoded struct {
		alias
		Mem zeroFlooredUint `json:"mem"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	decoded.IOCounters = presence
	*s = VMStatus(decoded.alias)
	s.Mem = uint64(decoded.Mem)
	return nil
}

func stampVMObservation(values []VM, observedAt time.Time) {
	for i := range values {
		values[i].ObservedAt = observedAt
	}
}

func stampContainerObservation(values []Container, observedAt time.Time) {
	for i := range values {
		values[i].ObservedAt = observedAt
	}
}

func stampClusterResourceObservation(values []ClusterResource, observedAt time.Time) {
	for i := range values {
		values[i].ObservedAt = observedAt
	}
}
