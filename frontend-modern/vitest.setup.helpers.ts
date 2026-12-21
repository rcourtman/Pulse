export const JEST_DOM_MATCHER_RE =
  /\b(?:toBeInTheDocument|toHaveAttribute|toHaveClass|toHaveTextContent|toBeVisible|toBeDisabled|toBeEnabled|toBeChecked|toHaveValue|toHaveStyle|toHaveFocus|toHaveAccessibleName|toHaveAccessibleDescription|toHaveAccessibleErrorMessage|toContainElement|toContainHTML|toBeEmptyDOMElement|toBeRequired|toBeInvalid|toBeValid|toHaveDescription|toHaveDisplayValue|toHaveErrorMessage|toHaveFormValues|toHaveRole|toBePartiallyChecked)\b/;

export const NON_ENGLISH_LOCALE_RE =
  /\b(?:setActiveLocale|setLocalePreference|loadLocaleCatalog|FIRST_LOCALIZATION_LOCALES|LOCALE_PREFERENCE|translateMessage)\b|navigator\.language|['"`](?:de|es|fr)(?:[-_][A-Za-z]+)?['"`]/;

export const FAST_WAIT_FOR_RE = /\bwaitFor\b|\bfind(?:All)?By[A-Z]|\bwaitForElementToBeRemoved\b/;

export function needsJestDomForSource(_filePath: string, source: string): boolean {
  return JEST_DOM_MATCHER_RE.test(source) || /@testing-library\/jest-dom/.test(source);
}

export function needsFastWaitForForSource(_filePath: string, source: string): boolean {
  return FAST_WAIT_FOR_RE.test(source);
}

export function needsNonEnglishLocalesForSource(source: string): boolean {
  return NON_ENGLISH_LOCALE_RE.test(source);
}
