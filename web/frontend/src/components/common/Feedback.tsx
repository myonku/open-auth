import type { ReactNode } from 'react';
import Alert from '@mui/material/Alert';
import Button from '@mui/material/Button';
import LinearProgress from '@mui/material/LinearProgress';
import { useTranslation } from 'react-i18next';
import { ApiError } from '../../api/client';
import errors from '../../i18n/zh-CN/errors';

type ErrorCode = keyof typeof errors.codes;

const statusCodes: Partial<Record<number, ErrorCode>> = {
  401: 'SESSION_REQUIRED',
  403: 'ACCESS_DENIED',
  404: 'NOT_FOUND',
  409: 'CONFLICT',
  429: 'RATE_LIMITED',
  503: 'DEPENDENCY_UNAVAILABLE',
};

function errorCode({ code, status }: ApiError): ErrorCode | undefined {
  return code && Object.hasOwn(errors.codes, code) ? code as ErrorCode : statusCodes[status];
}

export function Failure({ error, retry }: { error: unknown; retry?: () => void }) {
  const { t } = useTranslation(['errors', 'common']);
  const apiError = error instanceof ApiError ? error : undefined;
  const code = apiError && errorCode(apiError);
  const message = apiError ? t(code ? `codes.${code}` : 'generic') : t('connection');

  return (
    <Alert severity="error" action={retry && <Button color="inherit" size="small" onClick={retry}>{t('common:actions.retry')}</Button>}>
      {apiError?.requestId ? t('withRequestId', { message, requestId: apiError.requestId }) : message}
    </Alert>
  );
}

export function Resource<T>({ query, children }: {
  query: { loading: boolean; error?: unknown; data?: T; reload: () => void };
  children: (data: T) => ReactNode;
}) {
  const { t } = useTranslation('common');
  if (query.error) return <Failure error={query.error} retry={query.reload} />;
  if (query.data !== undefined) return children(query.data);
  return query.loading ? <LinearProgress aria-label={t('feedback.loading')} /> : null;
}
