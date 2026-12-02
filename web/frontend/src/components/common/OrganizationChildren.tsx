import { useState, type ReactNode } from 'react';
import ChevronRightRounded from '@mui/icons-material/ChevronRightRounded';
import Button from '@mui/material/Button';
import List from '@mui/material/List';
import ListItem from '@mui/material/ListItem';
import ListItemButton from '@mui/material/ListItemButton';
import ListItemText from '@mui/material/ListItemText';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import type { DirectoryPage } from '../../api/management';
import { useResource } from '../../hooks/useResource';
import { useDomainLabel } from '../../i18n/useDomainLabel';
import { Resource } from './Feedback';
import Section from './Section';

export default function OrganizationChildren({ parent, href, action, system = false }: {
  parent: string;
  href: (id: string) => string;
  action?: ReactNode;
  system?: boolean;
}) {
  const { t } = useTranslation(['management', 'common']);
  const label = useDomainLabel();
  const [cursors, setCursors] = useState(['']);
  const params = new URLSearchParams({ parent_id: parent, cursor: cursors.at(-1) ?? '' });
  const query = useResource<DirectoryPage>('/management/' + (system ? 'system-organizations' : 'directory') + '/children?' + params);

  return (
    <Section title={t('workspace.directChildren')} action={action}>
      <Resource query={query}>{({ data, next_cursor }) => data.length ? (
        <>
          <List disablePadding dense sx={{ maxHeight: '18rem', overflowY: 'auto' }}>
            {data.map((node) => <ListItem key={node.id} disablePadding divider>
              <ListItemButton component={Link} to={href(node.id)} sx={{ px: 1, gap: 1 }}>
                <ListItemText primary={node.name} secondary={label(node.kind)} sx={{ minWidth: 0, overflowWrap: 'anywhere' }} />
                <ChevronRightRounded fontSize="small" color="action" />
              </ListItemButton>
            </ListItem>)}
          </List>
          {(cursors.length > 1 || next_cursor) && <Stack direction="row" spacing={1} sx={{ justifyContent: 'flex-end' }}>
            <Button size="small" disabled={cursors.length < 2 || query.loading} onClick={() => setCursors((current) => current.slice(0, -1))}>
              {t('common:actions.previousPage')}
            </Button>
            <Button size="small" disabled={!next_cursor || query.loading} onClick={() => {
              if (next_cursor) setCursors((current) => [...current, next_cursor]);
            }}>{t('common:actions.nextPage')}</Button>
          </Stack>}
        </>
      ) : <Typography variant="body2" color="text.secondary">{t('workspace.noChildren')}</Typography>}</Resource>
    </Section>
  );
}
