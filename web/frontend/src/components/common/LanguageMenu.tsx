import { useId, useState } from 'react';
import TranslateRounded from '@mui/icons-material/TranslateRounded';
import IconButton from '@mui/material/IconButton';
import Menu from '@mui/material/Menu';
import MenuItem from '@mui/material/MenuItem';
import Tooltip from '@mui/material/Tooltip';
import { useTranslation } from 'react-i18next';
import { selectLocale } from '../../i18n';
import { localeOptions, resolveLocale } from '../../i18n/locales';

export default function LanguageMenu() {
  const { t, i18n } = useTranslation('common');
  const [anchor, setAnchor] = useState<HTMLElement | null>(null);
  const id = useId();
  const menuId = id + '-menu';
  const open = Boolean(anchor);
  const current = resolveLocale(i18n.resolvedLanguage);

  return (
    <>
      <Tooltip title={t('language.label')}>
        <IconButton
          id={id}
          size="small"
          aria-label={t('language.label')}
          aria-haspopup="menu"
          aria-expanded={open}
          aria-controls={open ? menuId : undefined}
          onClick={(event) => setAnchor(event.currentTarget)}
        >
          <TranslateRounded />
        </IconButton>
      </Tooltip>
      <Menu
        anchorEl={anchor}
        open={open}
        onClose={() => setAnchor(null)}
        slotProps={{
          list: { id: menuId, 'aria-labelledby': id },
          paper: { variant: 'outlined', elevation: 0, sx: { minWidth: '8rem', my: '4px' } },
        }}
        transformOrigin={{ horizontal: 'right', vertical: 'top' }}
        anchorOrigin={{ horizontal: 'right', vertical: 'bottom' }}
      >
        {localeOptions.map(({ id: locale, name }) => (
          <MenuItem
            key={locale}
            lang={locale}
            role="menuitemradio"
            selected={locale === current}
            aria-checked={locale === current}
            onClick={() => {
              setAnchor(null);
              void selectLocale(locale);
            }}
          >
            {name}
          </MenuItem>
        ))}
      </Menu>
    </>
  );
}
