import { useId, type ReactNode } from 'react';
import ArrowForwardRounded from '@mui/icons-material/ArrowForwardRounded';
import Box from '@mui/material/Box';
import Card from '@mui/material/Card';
import CardActionArea from '@mui/material/CardActionArea';
import Skeleton from '@mui/material/Skeleton';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { Link } from 'react-router';

interface WorkspaceLink {
  title: string;
  path: string;
  icon: ReactNode;
  description?: string;
}

const linkBody = {
  display: 'flex', alignItems: 'center', justifyContent: 'flex-start', gap: 1.5, px: 2, py: 1.5, height: '100%', minHeight: 76,
} as const;

function WorkspaceLinkCard({ title, path, icon, description }: WorkspaceLink) {
  const titleId = useId();
  const descriptionId = useId();
  return (
    <Card variant="outlined" sx={{ minWidth: 0 }}>
      <CardActionArea component={Link} to={path} aria-labelledby={titleId} aria-describedby={description ? descriptionId : undefined} sx={linkBody}>
        <Box sx={{ width: 36, height: 36, flexShrink: 0, display: 'grid', placeItems: 'center', borderRadius: 1,
          bgcolor: 'action.hover', color: 'text.primary' }}>{icon}</Box>
        <Stack spacing={0.25} sx={{ minWidth: 0, flex: 1, overflowWrap: 'anywhere' }}>
          <Typography id={titleId} variant="subtitle2" sx={{ fontWeight: 600 }}>{title}</Typography>
          {description && <Typography id={descriptionId} variant="caption" color="text.secondary">{description}</Typography>}
        </Stack>
        <ArrowForwardRounded fontSize="small" color="action" />
      </CardActionArea>
    </Card>
  );
}

function WorkspaceLinkGrid({ count, children }: { count: number; children: ReactNode }) {
  return (
    <Box sx={{ display: 'grid', gap: 1.25, gridTemplateColumns: {
      xs: 'minmax(0, 1fr)',
      sm: 'repeat(' + Math.min(count, 2) + ', minmax(0, 1fr))',
      lg: 'repeat(' + Math.min(count, 3) + ', minmax(0, 1fr))',
    } }}>
      {children}
    </Box>
  );
}

export function WorkspaceLinksSkeleton({ count }: { count: number }) {
  return (
    <WorkspaceLinkGrid count={count}>
      {Array.from({ length: count }, (_, index) => (
        <Card key={index} variant="outlined" sx={{ minWidth: 0 }}>
          <Box sx={linkBody}>
            <Skeleton animation="wave" variant="rounded" width={36} height={36} sx={{ flexShrink: 0 }} />
            <Stack spacing={0.5} sx={{ flex: 1, minWidth: 0 }}>
              <Skeleton animation="wave" variant="rounded" height={14} width="45%" />
              <Skeleton animation="wave" variant="rounded" height={12} width="72%" />
            </Stack>
            <Skeleton animation="wave" variant="rounded" width={20} height={14} sx={{ flexShrink: 0 }} />
          </Box>
        </Card>
      ))}
    </WorkspaceLinkGrid>
  );
}

export default function WorkspaceLinks({ items }: { items: WorkspaceLink[] }) {
  return (
    <WorkspaceLinkGrid count={items.length}>
      {items.map((item) => <WorkspaceLinkCard key={item.path} {...item} />)}
    </WorkspaceLinkGrid>
  );
}
