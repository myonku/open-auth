import { createInstance } from 'i18next';
import { initReactI18next } from 'react-i18next';
import { BRAND_NAME } from '../config/brand';
import { defaultLocale, localeOptions, resolveLocale, type Locale } from './locales';
import zhCN from './zh-CN';

type MessageCatalog<T> = {
  [Key in keyof T]: T[Key] extends string ? string : MessageCatalog<T[Key]>;
};

const resources = { 'zh-CN': zhCN } satisfies Record<Locale, MessageCatalog<typeof zhCN>>;
const storageKey = 'open-auth-locale';
export const defaultNamespace = 'common';
export const i18n = createInstance();

function readLocale(): Locale {
  try {
    return resolveLocale(localStorage.getItem(storageKey));
  } catch {
    return defaultLocale;
  }
}

function updateDocument(value?: string) {
  const locale = resolveLocale(value);
  const t = i18n.getFixedT(locale, defaultNamespace);
  document.documentElement.lang = locale;
  document.title = t('app.title', { brand: BRAND_NAME });
  document.querySelector<HTMLMetaElement>('meta[name="description"]')
    ?.setAttribute('content', t('app.description', { brand: BRAND_NAME }));
}

export async function initializeI18n() {
  await i18n.use(initReactI18next).init({
    resources,
    lng: readLocale(),
    supportedLngs: localeOptions.map(({ id }) => id),
    fallbackLng: defaultLocale,
    defaultNS: defaultNamespace,
    ns: Object.keys(zhCN),
    returnEmptyString: false,
    interpolation: { escapeValue: false },
  });

  updateDocument(i18n.resolvedLanguage);
  i18n.on('languageChanged', updateDocument);
}

export async function selectLocale(locale: Locale) {
  await i18n.changeLanguage(locale);
  try {
    localStorage.setItem(storageKey, locale);
  } catch {
    // An in-memory language selection is still available.
  }
}
