import { useTranslation } from 'react-i18next';
import Field, { PasswordField } from './Field';
import { NoteField } from './managementFields';
import MutationForm, { text } from './MutationForm';
import type { Result } from '../../api/management';

export default function LoginAliasForm({ endpoint, alias, version, managed, onSuccess, onConflict }: {
  endpoint: string; alias: string; version: string; managed?: boolean;
  onSuccess: (result: Result) => void; onConflict: () => void;
}) {
  const { t } = useTranslation(['management', 'common', 'auth']);
  return (
    <MutationForm endpoint={endpoint} action={t('account.saveAlias')} lookupReceipt onSuccess={onSuccess} onConflict={onConflict}
      fields={(data) => ({ login_alias: text(data, 'alias'), current_password: text(data, 'alias_password'), expected_version: version,
        ...(managed && { reason: text(data, 'reason') }) })}>
      <Field label={t('common:fields.loginAlias')} name="alias" defaultValue={alias} helperText={t('account.aliasHint')}
        autoComplete="off" slotProps={{ htmlInput: { maxLength: 32, autoCapitalize: 'off', spellCheck: false } }} />
      <PasswordField label={t('auth:credentials.fields.currentPassword')} name="alias_password" />
      {managed && <NoteField />}
    </MutationForm>
  );
}
