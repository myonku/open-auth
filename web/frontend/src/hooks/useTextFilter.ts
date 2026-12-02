import { useEffect, useState, type ChangeEvent, type CompositionEvent } from 'react';
import { TEXT_FILTER_DEBOUNCE_MS } from '../config/filters';

export function useTextFilter(maxLength?: number) {
  const [text, setText] = useState('');
  const [value, setValue] = useState('');
  const [composing, setComposing] = useState(false);
  const next = text.trim();

  useEffect(() => {
    if (composing || next === value) return;
    const timer = window.setTimeout(() => setValue(next), TEXT_FILTER_DEBOUNCE_MS);
    return () => window.clearTimeout(timer);
  }, [composing, next, value]);

  return {
    value,
    pending: composing || next !== value,
    field: {
      value: text,
      onChange: (event: ChangeEvent<HTMLInputElement | HTMLTextAreaElement>) => setText(event.target.value),
      slotProps: { htmlInput: {
        maxLength,
        onCompositionStart: () => setComposing(true),
        onCompositionEnd: (event: CompositionEvent<HTMLInputElement>) => {
          setText(event.currentTarget.value);
          setComposing(false);
        },
      } },
    },
  };
}
