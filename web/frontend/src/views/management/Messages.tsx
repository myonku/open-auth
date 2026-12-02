import { useEffect, useRef, useState } from 'react';
import Button from '@mui/material/Button';
import List from '@mui/material/List';
import ListItem from '@mui/material/ListItem';
import ListItemButton from '@mui/material/ListItemButton';
import ListItemText from '@mui/material/ListItemText';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import { Link, useParams } from 'react-router';
import { write } from '../../api/client';
import { messageReadEvent, type Message } from '../../api/messages';
import CursorControls from '../../components/common/CursorControls';
import { Failure, Resource } from '../../components/common/Feedback';
import PageContainer from '../../components/common/PageContainer';
import RecordPage, { RecordFields } from '../../components/common/RecordPage';
import { useCursorPage } from '../../hooks/useCursorPage';
import { useResource } from '../../hooks/useResource';
import { useDomainLabel } from '../../i18n/useDomainLabel';
import { orgPath } from '../../router/workspaceContext';

const path = '/account/messages';
const endpoint = '/management/messages';

export default function Messages() {
  const { messageId } = useParams();
  return messageId ? <MessageDetail key={messageId} id={messageId.toLowerCase()} /> : <MessageList />;
}

function MessageList() {
  const { t } = useTranslation(['management', 'navigation']);
  const label = useDomainLabel();
  const [unread, setUnread] = useState(false);
  const page = useCursorPage<Message>(unread ? endpoint + '?unread=true' : endpoint);
  const title = t('navigation:pages.messages');
  return <PageContainer title={title} breadcrumbs={[{ title: t('navigation:pages.account'), path: '/account' }, { title }]} onRefresh={page.reload}>
    <Stack spacing={1}>
      <Button aria-pressed={unread} onClick={() => setUnread(!unread)} sx={{ alignSelf: 'flex-end' }}>{t('messages.unreadOnly')}</Button>
      <Resource query={page}>{({ data }) => data.length ? <List disablePadding>
        {data.map((message) => <ListItem key={message.id} disablePadding divider>
          <ListItemButton component={Link} to={path + '/' + message.id} sx={{ gap: 1 }}>
            <ListItemText primary={t(`messages.${message.kind}`, { kind: label(message.request_kind), organization: message.organization })}
              secondary={new Date(message.created_at).toLocaleString()}
              slotProps={{ primary: { sx: { fontWeight: message.read_at ? 400 : 700, overflowWrap: 'anywhere' } } }} />
            {!message.read_at && <Typography variant="caption" color="primary.main" sx={{ flexShrink: 0 }}>{t('messages.unread')}</Typography>}
          </ListItemButton>
        </ListItem>)}
      </List> : <Typography color="text.secondary">{t('messages.empty')}</Typography>}</Resource>
      <CursorControls {...page} />
    </Stack>
  </PageContainer>;
}

function MessageDetail({ id }: { id: string }) {
  const { t } = useTranslation(['management', 'navigation']);
  const label = useDomainLabel();
  const query = useResource<Message>(endpoint + '/' + id);
  const [saved, setSaved] = useState<Message>();
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);
  const active = useRef<AbortController | null>(null);
  const message = query.data && (saved ?? query.data);
  const title = message ? t(`messages.${message.kind}`, { kind: label(message.request_kind), organization: message.organization }) : t('messages.detail');
  useEffect(() => () => active.current?.abort(), []);

  async function markRead() {
    if (active.current) return;
    const request = new AbortController();
    active.current = request;
    setBusy(true);
    setError(undefined);
    try {
      const result = await write<Message>('POST', endpoint + '/' + id + '/read', {}, crypto.randomUUID(), request.signal);
      if (!request.signal.aborted) setSaved(result);
      window.dispatchEvent(new Event(messageReadEvent));
    } catch (failure) {
      if (!request.signal.aborted) { setError(failure); query.reload(); }
    } finally {
      if (!request.signal.aborted) setBusy(false);
      active.current = null;
    }
  }

  return <RecordPage title={title} parent={{ title: t('navigation:pages.messages'), path }} onRefresh={query.reload}>
    {error !== undefined && <Failure error={error} />}
    <Resource query={query} loadingShape="fields">{(row) => {
      const current = message ?? row;
      const root = row.side === 'system' ? '/system' : orgPath(row.step_org_id);
      const request = row.kind === 'approval' ? root + '/approvals/' + row.request_id + '/' + row.side : '/account/requests/' + row.request_id;
      return <>
        <RecordFields fields={[
          { label: t('messages.receivedAt'), value: new Date(row.created_at).toLocaleString() },
          { label: t('fields.state'), value: current.read_at ? t('messages.read') : t('messages.unread') },
          ...(row.side ? [{ label: t('approvals.columns.side'), value: label(row.side) }] : []),
          ...(row.result_state ? [{ label: t('approvals.columns.outcome'), value: label(row.result_state) }] : []),
        ]} />
        <Stack direction="row" spacing={1}>
          <Button component={Link} to={request} variant="contained">{t('messages.openRequest')}</Button>
          {!current.read_at && <Button disabled={busy} onClick={() => void markRead()}>{t('messages.markRead')}</Button>}
        </Stack>
      </>;
    }}</Resource>
  </RecordPage>;
}
