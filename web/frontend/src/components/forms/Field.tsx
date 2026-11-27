import { useState } from 'react';
import { inputLabelClasses } from '@mui/material/InputLabel';
import { outlinedInputClasses } from '@mui/material/OutlinedInput';
import TextField, { type TextFieldProps } from '@mui/material/TextField';
import { styled } from '@mui/material/styles';
import { mergeSlotProps } from '@mui/material/utils';
import { useTranslation } from 'react-i18next';

const minNewPasswordLength = 15;
type FieldProps = Omit<TextFieldProps<'outlined'>, 'variant' | 'label'> & { label: string };

const LabeledField = styled(TextField)({
  [`& .${inputLabelClasses.root}.${inputLabelClasses.shrink}, & .${inputLabelClasses.root}.${inputLabelClasses.focused}`]: {
    position: 'static',
    transform: 'none',
    maxWidth: '100%',
    pointerEvents: 'auto',
  },
  [`& .${outlinedInputClasses.root}`]: { marginTop: 0 },
  '&[data-empty-picker] input:not(:focus)::-webkit-datetime-edit': { color: 'transparent' },
  '@supports not selector(::-webkit-datetime-edit)': {
    '&[data-empty-picker] input:not(:focus)': { color: 'transparent' },
  },
});

export default function Field({ label, type, onChange, onBlur, slotProps, ...props }: FieldProps) {
  const picker = type === 'datetime-local' || type === 'date' || type === 'time';
  const [hasValue, setHasValue] = useState(Boolean(props.defaultValue));
  const emptyPicker = picker && !(props.value ?? hasValue);

  return (
    <LabeledField
      fullWidth
      {...props}
      variant="outlined"
      label={label}
      type={type}
      data-empty-picker={emptyPicker || undefined}
      onChange={picker ? (event) => { setHasValue(Boolean(event.target.value)); onChange?.(event); } : onChange}
      onBlur={picker ? (event) => { setHasValue(Boolean(event.target.value)); onBlur?.(event); } : onBlur}
      slotProps={{
        ...slotProps,
        inputLabel: mergeSlotProps(slotProps?.inputLabel, { shrink: true }),
        input: mergeSlotProps(slotProps?.input, { notched: false }),
      }}
    />
  );
}

export function PasswordField({ fresh, ...props }: FieldProps & { fresh?: boolean }) {
  const { t } = useTranslation('auth');
  return (
    <Field
      required
      type="password"
      placeholder="••••••"
      autoComplete={fresh ? 'new-password' : 'current-password'}
      helperText={fresh ? t('credentials.passwordLength', { min: minNewPasswordLength }) : undefined}
      slotProps={{ htmlInput: { minLength: fresh ? minNewPasswordLength : undefined, spellCheck: false, autoCapitalize: 'off' } }}
      {...props}
    />
  );
}
