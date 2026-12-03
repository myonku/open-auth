import type { ReactNode } from 'react';
import MenuItem from '@mui/material/MenuItem';
import { useTranslation } from 'react-i18next';
import { EMPTY_ID } from '../../api/management';
import Field from './Field';
import { text } from './MutationForm';

export function NoteField() {
  const { t } = useTranslation('management');
  return <Field name="reason" label={t('fields.note')} required multiline minRows={2} slotProps={{ htmlInput: { maxLength: 1000 } }} />;
}

export function noneOrId(data: FormData, name: string) {
  return text(data, name).trim() || EMPTY_ID;
}

export function option(value: string, title: ReactNode) {
  return <MenuItem key={value} value={value}>{title}</MenuItem>;
}
