import DescriptionOutlined from '@mui/icons-material/DescriptionOutlined';
import NavigateNextRounded from '@mui/icons-material/NavigateNextRounded';
import Alert from '@mui/material/Alert';
import Chip from '@mui/material/Chip';
import List from '@mui/material/List';
import ListItem from '@mui/material/ListItem';
import ListItemButton from '@mui/material/ListItemButton';
import ListItemIcon from '@mui/material/ListItemIcon';
import ListItemText from '@mui/material/ListItemText';
import Stack from '@mui/material/Stack';
import Step from '@mui/material/Step';
import StepContent from '@mui/material/StepContent';
import StepLabel from '@mui/material/StepLabel';
import Stepper from '@mui/material/Stepper';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { documents, integrationPath, type IntegrationDirectory } from '../../api/integration';
import { getJSON } from '../../api/client';
import { Resource } from '../../components/common/Feedback';
import PageContainer from '../../components/common/PageContainer';
import Section from '../../components/common/Section';
import { useResource } from '../../hooks/useResource';

const steps = ['register', 'singleSignOn', 'admission'] as const;

export default function Onboarding() {
  const { t } = useTranslation(['public', 'navigation']);
  const directory = useResource<IntegrationDirectory>(integrationPath, getJSON);
  const title = t('navigation:pages.onboarding');

  return (
    <PageContainer title={title} breadcrumbs={[{ title: t('navigation:pages.overview'), path: '/' }, { title }]} onRefresh={directory.reload}>
      <Stack spacing={2}>
        <Section title={t('onboarding.flow')}>
          <Stepper orientation="vertical" activeStep={0} nonLinear>
            {steps.map((step) => (
              <Step key={step} expanded>
                <StepLabel>{t(`onboarding.steps.${step}.title`)}</StepLabel>
                <StepContent><Typography color="text.secondary" variant="body2">{t(`onboarding.steps.${step}.description`)}</Typography></StepContent>
              </Step>
            ))}
          </Stepper>
        </Section>
        <Section title={t('onboarding.documents.title')}>
          <Resource query={directory} loadingShape="fields">{(data) => {
            const entries = Object.values(documents).flatMap((document) => {
              const match = data.documents.find((entry) => entry.path === document.path);
              return match ? [{ ...document, title: match.title }] : [];
            });
            return (
              <Stack spacing={1}>
                <div><Chip size="small" variant="outlined" color="info"
                  label={data.status === 'draft' ? t('onboarding.documents.draftVersion', { version: data.version }) : data.version} /></div>
                {entries.length ? (
                  <List disablePadding>
                    {entries.map((entry) => (
                      <ListItem key={entry.route} disablePadding>
                        <ListItemButton component={Link} to={entry.route}>
                          <ListItemIcon><DescriptionOutlined /></ListItemIcon>
                          <ListItemText primary={entry.title} />
                          <NavigateNextRounded fontSize="small" />
                        </ListItemButton>
                      </ListItem>
                    ))}
                  </List>
                ) : <Alert severity="info">{t('onboarding.documents.noPublished')}</Alert>}
              </Stack>
            );
          }}</Resource>
        </Section>
      </Stack>
    </PageContainer>
  );
}
