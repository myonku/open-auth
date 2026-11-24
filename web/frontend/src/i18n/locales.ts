export const localeOptions = [
  { id: 'zh-CN', name: '简体中文' },
] as const;

export type Locale = (typeof localeOptions)[number]['id'];
export const defaultLocale: Locale = 'zh-CN';

export function resolveLocale(value?: string | null): Locale {
  return localeOptions.find(({ id }) => id === value)?.id ?? defaultLocale;
}
