export const RESOURCE_ANALYSIS_LABEL = 'Analysis';
export const RESOURCE_SAFE_SUMMARY_LABEL = 'Safe Summary';

export const formatResourceAnalysisSummary = (grade: string, score: number): string =>
  `${RESOURCE_ANALYSIS_LABEL} ${grade} · ${Math.round(score)}/100`;
