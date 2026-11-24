import { useCallback } from 'react';
import { useTranslation } from 'react-i18next';
import domain from './zh-CN/domain';

export function useDomainLabel() {
  const { t } = useTranslation('domain');

  return useCallback((value: string) => {
    return Object.hasOwn(domain, value) ? t(value as keyof typeof domain) : value;
  }, [t]);
}
