import { useState, type ReactNode } from 'react';
import Box from '@mui/material/Box';
import { useLocation } from 'react-router';
import type { Result } from '../../api/management';
import OperationResult from './OperationResult';

interface Props {
  children: (finish: (result: Result) => void) => ReactNode;
  onSaved?: () => void;
  onClose?: () => void;
}

export default function OperationContent(props: Props) {
  const { key } = useLocation();
  return <CurrentOperation key={key} {...props} />;
}

function CurrentOperation({ children, onSaved, onClose }: Props) {
  const [result, setResult] = useState<Result>();
  return <Box sx={{ maxWidth: '40rem' }}>
    {result ? <OperationResult result={result} onClose={() => { setResult(undefined); onClose?.(); }} /> : children((value) => {
      setResult(value);
      onSaved?.();
    })}
  </Box>;
}
