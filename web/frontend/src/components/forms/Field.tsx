import { useId } from 'react';
import FormControl from '@mui/material/FormControl';
import FormLabel from '@mui/material/FormLabel';
import TextField, { type TextFieldProps } from '@mui/material/TextField';
import { useTranslation } from 'react-i18next';

const minNewPasswordLength = 15;

export default function Field({ label, id, ...props }: TextFieldProps & { label: string }) {
  const generatedId = useId();
  const inputId = id ?? generatedId;
  return (
    <FormControl error={props.error} disabled={props.disabled} fullWidth>
      <FormLabel htmlFor={inputId} id={inputId + '-label'}>{label}</FormLabel>
      <TextField
        fullWidth
        variant="outlined"
        {...props}
        id={inputId}
        slotProps={{
          ...props.slotProps,
          select: { labelId: inputId + '-label', ...props.slotProps?.select },
        }}
      />
    </FormControl>
  );
}

export function PasswordField({ fresh, ...props }: TextFieldProps & { label: string; fresh?: boolean }) {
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
