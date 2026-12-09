import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";

export function ComicPageJump({ pageIndex, total, label, action, rangeError, onJump }: {
  pageIndex: number;
  total: number;
  label: string;
  action: string;
  rangeError: string;
  onJump: (index: number) => void;
}) {
  const [draft, setDraft] = useState<string | null>(null);
  const [invalid, setInvalid] = useState(false);
  const id = useId();
  const field = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (document.activeElement !== field.current) {
      setDraft(null);
      setInvalid(false);
    }
  }, [pageIndex, total]);

  const value = draft ?? String(pageIndex + 1);

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const input = value.trim();
    const page = Number(input);
    if (!/^\d+$/.test(input) || !Number.isSafeInteger(page) || page < 1 || page > total) {
      setInvalid(true);
      return;
    }
    setDraft(null);
    setInvalid(false);
    onJump(page - 1);
  }

  return (
    <form className="readerPageJump" onSubmit={submit}>
      <div className="readerPageJumpControls">
        <input
          ref={field}
          type="text"
          inputMode="numeric"
          autoComplete="off"
          spellCheck={false}
          aria-label={label}
          aria-describedby={invalid ? `${id}-total ${id}-error` : `${id}-total`}
          aria-invalid={invalid || undefined}
          value={value}
          onFocus={(event) => event.currentTarget.select()}
          onChange={(event) => { setDraft(event.target.value); setInvalid(false); }}
          onKeyDown={(event) => {
            if (event.key === "Enter" && event.nativeEvent.isComposing) event.preventDefault();
            if (event.key === "Escape") {
              setDraft(null);
              setInvalid(false);
            }
          }}
        />
        <span id={`${id}-total`}>/ {total}</span>
        <button type="submit">{action}</button>
      </div>
      {invalid && <small id={`${id}-error`} role="alert">{rangeError}</small>}
    </form>
  );
}
