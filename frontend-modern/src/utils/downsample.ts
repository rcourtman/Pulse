/**
 * Calculate optimal number of points for a given pixel width
 *
 * Best practices:
 * - For sparklines: ~1 point per 2 pixels (max ~80 points for small sparklines)
 * - For larger charts: ~1 point per 2-3 pixels
 * - Never more than width/2 points (overplotting provides no visual benefit)
 *
 * @param widthPx - Width of the chart in CSS pixels
 * @param chartType - Type of chart ('sparkline' | 'history')
 * @returns Optimal number of data points
 */
export function calculateOptimalPoints(
  widthPx: number,
  chartType: 'sparkline' | 'history' = 'history',
): number {
  if (chartType === 'sparkline') {
    // Sparklines are tiny - 1 point per 1.5-2 pixels is plenty
    // Min 20 points to show a trend, max 100 for small sparklines
    const points = Math.floor(widthPx / 1.5);
    return Math.min(100, Math.max(20, points));
  }

  // History charts - 1 point per 2 pixels is optimal
  // This provides smooth curves without overplotting
  // Min 60 points for basic trends, max 600 for very wide screens
  const points = Math.floor(widthPx / 2);
  return Math.min(600, Math.max(60, points));
}
