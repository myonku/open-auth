import Button from '@mui/material/Button';
import Stack from '@mui/material/Stack';
import { useTranslation } from 'react-i18next';

export default function CursorControls({ previous, next, loading }: {
  previous?: () => void; next?: () => void; loading: boolean;
}) {
  const { t } = useTranslation('common');
  if (!previous && !next) return null;
  return <Stack direction="row" spacing={1} sx={{ justifyContent: 'flex-end' }}>
    <Button disabled={loading || !previous} onClick={previous}>{t('actions.previousPage')}</Button>
    <Button disabled={loading || !next} onClick={next}>{t('actions.nextPage')}</Button>
  </Stack>;
}
