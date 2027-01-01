package ai

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// The same fill rate has to give the same forecast however often it is sampled.
func TestPatrolStorageForecastFollowsClockNotSampleCount(t *testing.T) {
	t.Parallel()
	now := time.Now()
	for _, every := range []time.Duration{30 * time.Second, 5 * time.Minute, time.Hour} {
		t.Run(every.String(), func(t *testing.T) {
			var points []models.MetricPoint
			for at := now.Add(-48 * time.Hour); !at.After(now); at = at.Add(every) {
				points = append(points, models.MetricPoint{Value: 75 - now.Sub(at).Hours(), Timestamp: at})
			}
			ps := NewPatrolService(nil, nil)
			ps.SetMetricsHistoryProvider(&precomputeMetricsHistoryProvider{
				storage: map[string][]models.MetricPoint{"storage-1:usage": points},
			})
			intel := ps.seedPrecomputeIntelligenceState(newPatrolRuntimeState(models.StateSnapshot{
				Storage: []models.Storage{{ID: "storage-1", Name: "tank", Usage: 75}},
			}), nil)
			if len(intel.forecasts) != 1 {
				t.Fatalf("a storage filling 1%% an hour got %d forecasts, want 1", len(intel.forecasts))
			}
			f := intel.forecasts[0]
			if f.dailyChange < 23.5 || f.dailyChange > 24.5 || f.daysToFull != 2 {
				t.Fatalf("forecast = %+.2f%%/day, full in %d days; want +24%%/day, 2 days", f.dailyChange, f.daysToFull)
			}
		})
	}
}

// A pool that swings up and down keeps its high reading, without a fill date.
func TestPatrolStorageForecastNamesNoDateForSwingingUsage(t *testing.T) {
	t.Parallel()
	now := time.Now()
	var points []models.MetricPoint
	for hour := 60; hour >= 1; hour-- {
		points = append(points, models.MetricPoint{Value: 85 + float64(hour*7%11) - 5, Timestamp: now.Add(-time.Duration(hour) * time.Hour)})
	}
	ps := NewPatrolService(nil, nil)
	ps.SetMetricsHistoryProvider(&precomputeMetricsHistoryProvider{
		storage: map[string][]models.MetricPoint{"storage-1:usage": points},
	})
	intel := ps.seedPrecomputeIntelligenceState(newPatrolRuntimeState(models.StateSnapshot{
		Storage: []models.Storage{{ID: "storage-1", Name: "tank", Usage: 90}},
	}), nil)
	if len(intel.forecasts) != 1 || intel.forecasts[0].daysToFull != -1 {
		t.Fatalf("forecasts = %+v, want one without a fill date", intel.forecasts)
	}
}

// Minutes of history say nothing about the coming days.
func TestPatrolStorageForecastNeedsHoursOfHistory(t *testing.T) {
	t.Parallel()
	now := time.Now()
	var points []models.MetricPoint
	for i := 60; i >= 0; i-- {
		points = append(points, models.MetricPoint{Value: 85 - float64(i)*0.02, Timestamp: now.Add(-time.Duration(i) * 10 * time.Second)})
	}
	ps := NewPatrolService(nil, nil)
	ps.SetMetricsHistoryProvider(&precomputeMetricsHistoryProvider{
		storage: map[string][]models.MetricPoint{"storage-1:usage": points},
	})
	intel := ps.seedPrecomputeIntelligenceState(newPatrolRuntimeState(models.StateSnapshot{
		Storage: []models.Storage{{ID: "storage-1", Name: "tank", Usage: 85}},
	}), nil)
	if len(intel.forecasts) != 0 {
		t.Fatalf("ten minutes of history produced a forecast: %+v", intel.forecasts[0])
	}
}
