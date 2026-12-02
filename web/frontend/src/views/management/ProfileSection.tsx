import { useRef, useState } from 'react';
import PhotoCameraOutlined from '@mui/icons-material/PhotoCameraOutlined';
import Alert from '@mui/material/Alert';
import Avatar from '@mui/material/Avatar';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import ButtonBase from '@mui/material/ButtonBase';
import Stack from '@mui/material/Stack';
import Tooltip from '@mui/material/Tooltip';
import { useTranslation } from 'react-i18next';
import { ApiError, avatarMutation, get } from '../../api/client';
import type { Profile, Result } from '../../api/management';
import { Failure } from '../../components/common/Feedback';
import Field from '../../components/forms/Field';
import MutationForm from '../../components/forms/MutationForm';
import useNotifications from '../../hooks/useNotifications/useNotifications';
import { useSession } from '../../router/session';

export default function ProfileSection({ profile, refreshing, reloadProfile }: {
  profile: Profile;
  refreshing: boolean;
  reloadProfile: () => void;
}) {
  const { t } = useTranslation(['management', 'common']);
  const { reload: reloadSession } = useSession();
  const notifications = useNotifications();
  const [name, setName] = useState(profile.display_name);
  const [phone, setPhone] = useState(profile.phone ?? '');
  const [submittedVersion, setSubmittedVersion] = useState<string>();
  const input = useRef<HTMLInputElement>(null);
  const pending = useRef<{ file?: File; key: string; version: string } | null>(null);
  const inFlight = useRef(false);
  const [uploading, setUploading] = useState(false);
  const [avatarError, setAvatarError] = useState<unknown>();
  const [uncertainAvatar, setUncertainAvatar] = useState(false);
  const displayName = name.trim();
  const contactPhone = phone.trim();
  const changed = displayName !== profile.display_name.trim() || contactPhone !== (profile.phone ?? '').trim();
  const awaitingProfile = refreshing || submittedVersion === profile.version;
  const avatarDisabled = uploading || uncertainAvatar || awaitingProfile;
  const uploadLabel = t('account.uploadAvatar');

  function saved(version: string) {
    setSubmittedVersion(version);
    reloadProfile();
    reloadSession();
    notifications.show(t('account.profileSaved'), { severity: 'success', autoHideDuration: 3000 });
  }

  function refreshConflict() {
    reloadProfile();
    notifications.show(t('common:feedback.staleRecord'), { severity: 'warning', autoHideDuration: 4500 });
  }

  async function submitAvatar(file?: File) {
    if (inFlight.current || awaitingProfile) return;
    inFlight.current = true;
    setUploading(true);
    setAvatarError(undefined);
    const change = pending.current ?? { file, key: crypto.randomUUID(), version: profile.version };
    pending.current = change;
    try {
      if (uncertainAvatar) {
        try {
          await get<Result>('/management/operations/by-key/' + change.key);
        } catch (failure) {
          if (!(failure instanceof ApiError) || failure.status !== 404) throw failure;
          await avatarMutation<Result>(change.file, change.version, change.key);
        }
      } else {
        await avatarMutation<Result>(change.file, change.version, change.key);
      }
      pending.current = null;
      setUncertainAvatar(false);
      saved(change.version);
    } catch (failure) {
      setAvatarError(failure);
      const retry = !(failure instanceof ApiError) || failure.status >= 500;
      setUncertainAvatar(retry);
      if (!retry) pending.current = null;
      if (failure instanceof ApiError && [409, 412].includes(failure.status)) refreshConflict();
    } finally {
      inFlight.current = false;
      setUploading(false);
      if (input.current) input.current.value = '';
    }
  }

  return (
    <Box sx={{ maxWidth: '40rem' }}>
      <MutationForm endpoint="/management/me/profile" action={t('account.saveProfile')} lookupReceipt
        disabled={!changed || !displayName || avatarDisabled}
        fields={() => ({ display_name: displayName, phone: contactPhone, expected_version: profile.version })}
        onSuccess={() => saved(profile.version)} onConflict={refreshConflict}>
        <Stack direction="row" useFlexGap sx={{ gap: 1, alignItems: 'center', flexWrap: 'wrap' }}>
          <Tooltip title={uploadLabel}>
            <span>
              <ButtonBase type="button" aria-label={uploadLabel} disabled={avatarDisabled} onClick={() => input.current?.click()}
                sx={{ borderRadius: '50%', '&:hover .MuiAvatar-root': { opacity: 0.85 },
                  '&.Mui-focusVisible': { outline: '2px solid', outlineColor: 'primary.main', outlineOffset: 3 } }}>
                <Avatar alt="" src={profile.has_avatar ? '/v1/profile/avatar?v=' + profile.version : undefined}
                  sx={{ width: { xs: 88, sm: 104 }, height: { xs: 88, sm: 104 }, fontSize: '2.5rem' }}>
                  {Array.from(profile.display_name)[0]}
                </Avatar>
                <Box component="span" sx={{ position: 'absolute', insetInlineEnd: 0, bottom: 0, display: 'grid', placeItems: 'center',
                  width: 32, height: 32, borderRadius: '50%', border: 2, borderColor: 'background.paper',
                  bgcolor: 'primary.main', color: 'primary.contrastText' }}><PhotoCameraOutlined fontSize="small" /></Box>
              </ButtonBase>
            </span>
          </Tooltip>
          <input type="file" ref={input} hidden accept="image/jpeg,image/png" disabled={avatarDisabled}
            onChange={(event) => { const file = event.currentTarget.files?.[0]; if (file) void submitAvatar(file); }} />
          {profile.has_avatar && <Button type="button" disabled={avatarDisabled} onClick={() => void submitAvatar()}>
            {t('account.removeAvatar')}
          </Button>}
        </Stack>
        {avatarError !== undefined && <Failure error={avatarError} />}
        {uncertainAvatar && <Alert severity="warning" action={<Button type="button" disabled={uploading || awaitingProfile} onClick={() => void submitAvatar()}>
          {t('common:feedback.checkReceipt')}
        </Button>}>{t('common:feedback.receiptPending')}</Alert>}
        <Field label={t('common:fields.displayName')} name="name" required autoComplete="name" value={name}
          onChange={(event) => setName(event.target.value)} slotProps={{ htmlInput: { maxLength: 160 } }} />
        <Field label={t('account.phoneOptional')} name="phone" type="tel" autoComplete="tel" value={phone}
          onChange={(event) => setPhone(event.target.value)} slotProps={{ htmlInput: { maxLength: 32 } }} />
      </MutationForm>
    </Box>
  );
}
