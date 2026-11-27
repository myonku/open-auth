import type { ReactNode } from 'react';
import Alert from '@mui/material/Alert';
import Button from '@mui/material/Button';
import Box from '@mui/material/Box';
import Card from '@mui/material/Card';
import CardContent from '@mui/material/CardContent';
import Skeleton from '@mui/material/Skeleton';
import Stack from '@mui/material/Stack';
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

type LoadingShape = 'text' | 'fields' | 'article';

export function LoadingSkeleton({ shape = 'text', label }: { shape?: LoadingShape; label?: string }) {
  const { t } = useTranslation('common');
  if (shape === 'article') {
    return (
      <Card role="status" aria-label={label ?? t('feedback.loading')} variant="outlined">
        <CardContent>
          <Stack spacing={1}>
            <Skeleton animation="wave" width="min(16rem, 65%)" height={28} />
            {[92, 100, 78, 54].map((width) => <Skeleton key={width} animation="wave" width={`${width}%`} height={20} />)}
          </Stack>
        </CardContent>
      </Card>
    );
  }
  return (
    <Stack role="status" aria-label={label ?? t('feedback.loading')} spacing={2} sx={{ py: 1 }}>
      {shape === 'text' ? (
        <Stack spacing={0.5}>
          <Skeleton animation="wave" width="76%" />
          <Skeleton animation="wave" width="52%" />
        </Stack>
      ) : (
        <Box sx={{ display: 'grid', gridTemplateColumns: { xs: 'minmax(0, 1fr)', sm: 'repeat(2, minmax(0, 1fr))' }, gap: 2 }}>
          {Array.from({ length: 4 }, (_, index) => (
            <Skeleton key={index} animation="wave" variant="rounded" height={72} />
          ))}
        </Box>
      )}
    </Stack>
  );
}

export function Resource<T>({ query, children, loadingShape }: {
  query: { loading: boolean; error?: unknown; data?: T; reload: () => void };
  children: (data: T) => ReactNode;
  loadingShape?: LoadingShape;
}) {
  if (query.error) return <Failure error={query.error} retry={query.reload} />;
  if (query.data !== undefined) return children(query.data);
  return query.loading ? <LoadingSkeleton shape={loadingShape} /> : null;
}
