export function getReportingGenerateSelectionRequiredMessage(): string {
  return 'Please select at least one resource';
}

export function getReportingGenerateSuccessMessage(): string {
  return 'Report generated successfully';
}

export function getReportingGenerateErrorMessage(): string {
  return 'Pulse could not generate the report. Try again. If it keeps failing, check the Pulse server logs.';
}

export function getReportingCatalogErrorMessage(): string {
  return 'Pulse could not load the report options. Retry to load them again.';
}

export function getReportingInventoryExportSuccessMessage(): string {
  return 'VM inventory export generated successfully';
}

export function getReportingInventoryExportErrorMessage(): string {
  return 'Pulse could not generate the VM inventory export. Try again. If it keeps failing, check the Pulse server logs.';
}

export function formatReportingFilenameDate(date: Date, style: 'utc_yyyymmdd'): string {
  const year = date.getUTCFullYear();
  const month = String(date.getUTCMonth() + 1).padStart(2, '0');
  const day = String(date.getUTCDate()).padStart(2, '0');

  switch (style) {
    case 'utc_yyyymmdd':
      return `${year}${month}${day}`;
  }
}

function decodeRFC5987Value(value: string): string {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

export function resolveReportingDownloadFilename(
  contentDisposition: string | null,
  fallbackFilename: string,
): string {
  if (typeof contentDisposition !== 'string' || contentDisposition.trim() === '') {
    return fallbackFilename;
  }

  const encodedMatch = contentDisposition.match(/filename\*=UTF-8''([^;]+)/i);
  if (encodedMatch && encodedMatch[1]) {
    return decodeRFC5987Value(encodedMatch[1].trim());
  }

  const quotedMatch = contentDisposition.match(/filename="([^"]+)"/i);
  if (quotedMatch && quotedMatch[1]) {
    return quotedMatch[1];
  }

  const plainMatch = contentDisposition.match(/filename=([^;]+)/i);
  if (plainMatch && plainMatch[1]) {
    return plainMatch[1].trim();
  }

  return fallbackFilename;
}
