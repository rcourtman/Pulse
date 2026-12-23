package ai

import (
	"regexp"
	"strings"
	"time"
)

// patrolOSSupport is when each release stops getting free security fixes, from
// its publisher's own schedule. For Debian that is the end of long-term
// support, and for Ubuntu the end of standard support. A release that is not
// listed is never reported. Checked 23 December 2026.
var patrolOSSupport = map[string]map[string]string{
	"Debian": {
		"7": "2018-05-31", "8": "2020-06-30", "9": "2022-07-01", "10": "2024-06-30",
		"11": "2026-08-31", "12": "2028-06-30", "13": "2030-06-30",
	},
	"Ubuntu": {
		"16.04": "2021-04-02", "18.04": "2023-05-31", "20.04": "2025-05-31", "22.04": "2027-06-01",
		"22.10": "2023-07-20", "23.04": "2024-01-20", "23.10": "2024-07-12", "24.04": "2029-05-31",
		"24.10": "2025-07-10", "25.04": "2026-01-15", "25.10": "2026-07-09", "26.04": "2031-05-29",
		"26.10": "2027-07-15",
	},
	"Proxmox VE": {
		"6": "2022-09-30", "7": "2024-07-31", "8": "2026-08-31",
	},
	"Alpine": {
		"3.15": "2023-11-01", "3.16": "2024-05-23", "3.17": "2024-11-22", "3.18": "2025-05-09",
		"3.19": "2025-11-01", "3.20": "2026-04-01", "3.21": "2026-11-01", "3.22": "2027-05-01",
		"3.23": "2027-11-01", "3.24": "2028-06-01", "3.25": "2028-11-01",
	},
	"CentOS":        {"6": "2020-11-30", "7": "2024-06-30", "8": "2021-12-31"},
	"CentOS Stream": {"8": "2024-05-31", "9": "2027-05-31", "10": "2030-05-31"},
	"Rocky Linux":   {"8": "2029-05-31", "9": "2032-05-31", "10": "2035-05-31"},
	"AlmaLinux":     {"8": "2029-05-31", "9": "2032-05-31", "10": "2035-05-31"},
	"Fedora": {
		"38": "2024-05-21", "39": "2024-11-26", "40": "2025-05-13", "41": "2025-12-15",
		"42": "2026-05-27", "43": "2026-12-02", "44": "2027-06-02", "45": "2027-12-08",
	},
}

var patrolOSVersion = regexp.MustCompile(`\d+(\.\d+)?`)

// patrolOSRelease reads a system's name and version as an agent, a guest agent
// or os-release reports them, and returns its name and support end. It says
// nothing about a system it does not know for certain.
func patrolOSRelease(name, version string) (label string, end time.Time, known bool) {
	lower := strings.ToLower(name)
	system := ""
	switch {
	case strings.Contains(lower, "proxmox ve"), strings.Contains(lower, "proxmox virtual environment"):
		system = "Proxmox VE"
	case strings.Contains(lower, "proxmox"):
		// Backup Server and Mail Gateway have version numbers of their own.
		return "", time.Time{}, false
	case strings.Contains(lower, "centos") && strings.Contains(lower+" "+strings.ToLower(version), "stream"):
		system = "CentOS Stream"
	default:
		for word, known := range map[string]string{
			"debian": "Debian", "ubuntu": "Ubuntu", "alpine": "Alpine", "centos": "CentOS",
			"rocky": "Rocky Linux", "almalinux": "AlmaLinux", "fedora": "Fedora",
		} {
			if strings.Contains(lower, word) {
				system = known
			}
		}
	}
	if system == "" {
		return "", time.Time{}, false
	}
	number := patrolOSVersion.FindString(version)
	if number == "" {
		number = patrolOSVersion.FindString(name)
	}
	if system != "Ubuntu" && system != "Alpine" {
		number, _, _ = strings.Cut(number, ".")
	}
	date, listed := patrolOSSupport[system][number]
	if !listed {
		return "", time.Time{}, false
	}
	end, err := time.Parse(time.DateOnly, date)
	return system + " " + number, end, err == nil
}
