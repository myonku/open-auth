import { useRef, useState } from 'react';
import Alert from '@mui/material/Alert';
import Avatar from '@mui/material/Avatar';
import Button from '@mui/material/Button';
import Stack from '@mui/material/Stack';
import { useTranslation } from 'react-i18next';
import { ApiError, avatarMutation, get } from '../../api/client';
import type { Profile, Result } from '../../api/management';
import { Failure, Resource } from '../../components/common/Feedback';
import Field from '../../components/forms/Field';
import MutationForm, { text } from '../../components/forms/MutationForm';
import useNotifications from '../../hooks/useNotifications/useNotifications';
import { useResource } from '../../hooks/useResource';
import { useSession } from '../../router/session';

export default function ProfileSection() {
  const { t } = useTranslation(['management', 'common']);
  const { reload } = useSession();
  const query = useResource<Profile>('/profile');
  const notifications = useNotifications();
  function saved() {
    query.reload();
    reload();
    notifications.show(t('account.profileSaved'), { severity: 'success', autoHideDuration: 3000 });
  }
  function refreshConflict() {
    query.reload();
    notifications.show(t('common:feedback.staleRecord'), { severity: 'warning', autoHideDuration: 4500 });
  }
  return (
    <Resource query={query} loadingShape="fields">{(profile) => (
      <Stack spacing={3}>
        <AvatarControl key={profile.version} profile={profile} onSaved={saved} onConflict={refreshConflict} />
        <MutationForm key={'name-' + profile.version} endpoint="/profile/display-name" method="PATCH" action={t('account.saveName')}
          lookupReceipt fields={(data) => ({ display_name: text(data, 'name'), expected_version: profile.version })}
          onSuccess={saved} onConflict={refreshConflict}>
          <Field label={t('common:fields.displayName')} name="name" required autoComplete="name" defaultValue={profile.display_name}
            slotProps={{ htmlInput: { maxLength: 160 } }} />
        </MutationForm>
        <MutationForm key={'phone-' + profile.version} endpoint="/profile/phone" method="PATCH" action={t('account.savePhone')}
          lookupReceipt fields={(data) => ({ phone: text(data, 'phone').trim() || null, expected_version: profile.version })}
          onSuccess={saved} onConflict={refreshConflict}>
          <Field label={t('account.phoneOptional')} name="phone" type="tel" autoComplete="tel" defaultValue={profile.phone ?? ''}
            slotProps={{ htmlInput: { maxLength: 32 } }} />
        </MutationForm>
      </Stack>
    )}</Resource>
  );
}

function AvatarControl({ profile, onSaved, onConflict }: { profile: Profile; onSaved: () => void; onConflict: () => void }) {
  const { t } = useTranslation(['management', 'common']);
  const input = useRef<HTMLInputElement>(null);
  const pending = useRef<{ file?: File; key: string } | null>(null);
  const inFlight = useRef(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const [uncertain, setUncertain] = useState(false);

  async function submit(file?: File) {
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    setError(undefined);
    const change = pending.current ?? { file, key: crypto.randomUUID() };
    pending.current = change;
    try {
      if (uncertain) {
        try {
          await get<Result>('/management/operations/by-key/' + change.key);
        } catch (failure) {
          if (!(failure instanceof ApiError) || failure.status !== 404) throw failure;
          await avatarMutation<Result>(change.file, profile.version, change.key);
        }
      } else {
        await avatarMutation<Result>(change.file, profile.version, change.key);
      }
      pending.current = null;
      setUncertain(false);
      onSaved();
    } catch (failure) {
      setError(failure);
      const retry = !(failure instanceof ApiError) || failure.status >= 500;
      setUncertain(retry);
      if (!retry) pending.current = null;
      if (failure instanceof ApiError && [409, 412].includes(failure.status)) onConflict();
    } finally {
      inFlight.current = false;
      setBusy(false);
      if (input.current) input.current.value = '';
    }
  }

  return (
    <Stack spacing={1}>
      <Stack direction="row" spacing={1} sx={{ alignItems: 'center', flexWrap: 'wrap' }}>
        <Avatar alt={t('account.avatar')} src={profile.has_avatar ? '/v1/profile/avatar?v=' + profile.version : undefined}
          sx={{ width: 52, height: 52 }}>{Array.from(profile.display_name)[0]}</Avatar>
        <input type="file" ref={input} hidden accept="image/jpeg,image/png" aria-label={t('account.uploadAvatar')}
          onChange={(event) => { const file = event.currentTarget.files?.[0]; if (file) void submit(file); }} />
        <Button variant="outlined" disabled={busy || uncertain} onClick={() => input.current?.click()}>{t('account.uploadAvatar')}</Button>
        {profile.has_avatar && <Button disabled={busy || uncertain} onClick={() => void submit()}>{t('account.removeAvatar')}</Button>}
      </Stack>
      {error !== undefined && <Failure error={error} />}
      {uncertain && <Alert severity="warning" action={<Button disabled={busy} onClick={() => void submit()}>
        {t('common:feedback.checkReceipt')}
      </Button>}>{t('common:feedback.receiptPending')}</Alert>}
    </Stack>
  );
}
