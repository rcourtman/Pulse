export const JEST_DOM_MATCHER_RE =
  /\b(?:toBeInTheDocument|toHaveAttribute|toHaveClass|toHaveTextContent|toBeVisible|toBeDisabled|toBeEnabled|toBeChecked|toHaveValue|toHaveStyle|toHaveFocus|toHaveAccessibleName|toHaveAccessibleDescription|toHaveAccessibleErrorMessage|toContainElement|toContainHTML|toBeEmptyDOMElement|toBeRequired|toBeInvalid|toBeValid|toHaveDescription|toHaveDisplayValue|toHaveErrorMessage|toHaveFormValues|toHaveRole|toBePartiallyChecked)\b/;

export const NON_ENGLISH_LOCALE_RE =
  /\b(?:setActiveLocale|setLocalePreference|loadLocaleCatalog|FIRST_LOCALIZATION_LOCALES|LOCALE_PREFERENCE|translateMessage)\b|navigator\.language|['"`](?:de|es|fr)(?:[-_][A-Za-z]+)?['"`]/;

export function needsJestDomForSource(filePath: string, source: string): boolean {
  if (filePath.endsWith('.tsx')) return true;
  return JEST_DOM_MATCHER_RE.test(source) || /@testing-library\/jest-dom/.test(source);
}

export function needsNonEnglishLocalesForSource(source: string): boolean {
  return NON_ENGLISH_LOCALE_RE.test(source);
}
