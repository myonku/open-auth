import { type ReactNode } from 'react';
import Alert from '@mui/material/Alert';
import Card from '@mui/material/Card';
import CardContent from '@mui/material/CardContent';
import Link from '@mui/material/Link';
import Table from '@mui/material/Table';
import TableBody from '@mui/material/TableBody';
import TableCell from '@mui/material/TableCell';
import TableContainer from '@mui/material/TableContainer';
import TableHead from '@mui/material/TableHead';
import TableRow from '@mui/material/TableRow';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import { Link as RouterLink } from 'react-router';
import ReactMarkdown, { type Components } from 'react-markdown';
import remarkGfm from 'remark-gfm';
import { getDocument } from '../../api/client';
import { documents, integrationPath } from '../../api/integration';
import PageContainer from '../../components/common/PageContainer';
import { Resource } from '../../components/common/Feedback';
import { useResource } from '../../hooks/useResource';

function SectionHeading({ children, line }: { children: ReactNode; line?: number }) {
  const id = typeof children === 'string'
    ? children.trim().toLowerCase().replace(/[^\p{L}\p{N}\s-]/gu, '').replace(/\s+/g, '-')
    : 'section-' + line;

  return (
    <Typography component="h2" variant="h6" id={id} tabIndex={-1} gutterBottom>
      <Link component={RouterLink} to={'#' + encodeURIComponent(id)} color="inherit" underline="hover">{children}</Link>
    </Typography>
  );
}

function DocumentTable({ children }: { children?: ReactNode }) {
  const { t } = useTranslation('public');
  return (
    <TableContainer role="region" aria-label={t('onboarding.documents.tableLabel')} tabIndex={0}>
      <Table size="small">{children}</Table>
    </TableContainer>
  );
}

const components: Components = {
  h1: ({ children }) => <Typography component="h2" variant="h5" gutterBottom>{children}</Typography>,
  h2: ({ children, node }) => <SectionHeading line={node?.position?.start.line}>{children}</SectionHeading>,
  h3: ({ children }) => <Typography component="h3" variant="subtitle1" gutterBottom>{children}</Typography>,
  p: ({ children }) => <Typography component="p" gutterBottom>{children}</Typography>,
  a: ({ href, children }) => {
    const path = href?.split('#', 1)[0];
    const document = Object.values(documents).find((entry) => entry.path === path);
    const route = document?.route ?? (path === integrationPath ? '/onboarding' : undefined);
    if (route && path && href) return <Link component={RouterLink} to={route + href.slice(path.length)}>{children}</Link>;
    if (href?.startsWith('#')) return <Link component={RouterLink} to={href}>{children}</Link>;
    return <Link href={href}>{children}</Link>;
  },
  pre: ({ children }) => <TableContainer component="pre" tabIndex={0}>{children}</TableContainer>,
  table: DocumentTable,
  thead: ({ children }) => <TableHead>{children}</TableHead>,
  tbody: ({ children }) => <TableBody>{children}</TableBody>,
  tr: ({ children }) => <TableRow>{children}</TableRow>,
  th: ({ children }) => <TableCell>{children}</TableCell>,
  td: ({ children }) => <TableCell>{children}</TableCell>,
};

export default function IntegrationDocument({ document }: { document: keyof typeof documents }) {
  const { t } = useTranslation(['public', 'navigation']);
  const { path } = documents[document];
  const markdown = useResource(path, getDocument);
  const title = t(`navigation:pages.${document}`);

  return (
    <PageContainer title={title}
      breadcrumbs={[
        { title: t('navigation:pages.overview'), path: '/' },
        { title: t('navigation:pages.onboarding'), path: '/onboarding' },
        { title },
      ]}
      onRefresh={markdown.reload} sourceLink={{ href: path, label: t('onboarding.documents.viewSource') }}>
      <Resource query={markdown} loadingShape="article">{(source) => source.trim() ? (
        <Card component="article" variant="outlined">
          <CardContent>
            <ReactMarkdown skipHtml disallowedElements={['img']} remarkPlugins={[remarkGfm]} components={components}>
              {source}
            </ReactMarkdown>
          </CardContent>
        </Card>
      ) : <Alert severity="info">{t('onboarding.documents.empty')}</Alert>}</Resource>
    </PageContainer>
  );
}
