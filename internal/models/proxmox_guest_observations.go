package models

// GuestObservationsForNodes detaches the last accepted producer tuples for one
// connection's failed nodes. It is not a canonical/merged consumer projection:
// missing enumeration must not rebuild memory, disk or CPU from partial views.
// Copy only these guests, not unrelated hosts, disks or Kubernetes inventories.
func (s *State) GuestObservationsForNodes(instance string, nodes map[string]struct{}) ([]VM, []Container) {
	if s == nil || len(nodes) == 0 {
		return nil, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var vms []VM
	var containers []Container
	for _, vm := range s.VMs {
		if _, selected := nodes[vm.Node]; !selected || vm.Instance != instance {
			continue
		}
		copied := cloneVM(vm)
		copied.OnBoot = cloneBoolPtr(vm.OnBoot)
		vms = append(vms, copied)
	}
	for _, ct := range s.Containers {
		if _, selected := nodes[ct.Node]; !selected || ct.Instance != instance {
			continue
		}
		copied := cloneContainer(ct)
		copied.OnBoot = cloneBoolPtr(ct.OnBoot)
		containers = append(containers, copied)
	}
	return vms, containers
}

// GuestOnBoot returns the start-at-boot setting last read for one guest, nil
// when it is unknown.
func (s *State) GuestOnBoot(guestID string) *bool {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.VMs {
		if s.VMs[i].ID == guestID {
			return cloneBoolPtr(s.VMs[i].OnBoot)
		}
	}
	for i := range s.Containers {
		if s.Containers[i].ID == guestID {
			return cloneBoolPtr(s.Containers[i].OnBoot)
		}
	}
	return nil
}
