// Modal dialog (GIT-7 spec §5.4, §3.6, §7): focus trap, Esc closes (unless dismissible=false),
// focus returns to the opener, the rest of the page is inert.
import type { ComponentChildren } from "preact";
import { useEffect, useRef } from "preact/hooks";

const FOCUSABLE =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

interface Props {
  labelledBy: string;
  describedBy?: string;
  onClose?: () => void; // omitted: Esc does nothing (session dialog)
  variant?: "center" | "drawer" | "sheet";
  initialFocus?: string; // selector inside the dialog
  children: ComponentChildren;
}

function setInert(on: boolean) {
  for (const id of ["app-header", "app-main", "app-footer"]) {
    const el = document.getElementById(id);
    if (!el) continue;
    if (on) el.setAttribute("inert", "");
    else el.removeAttribute("inert");
  }
}

export function Modal({ labelledBy, describedBy, onClose, variant = "center", initialFocus, children }: Props) {
  const ref = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const opener = document.activeElement as HTMLElement | null;
    setInert(true);
    const root = ref.current!;
    const first = (initialFocus && root.querySelector<HTMLElement>(initialFocus)) || root.querySelector<HTMLElement>(FOCUSABLE) || root;
    first.focus();
    return () => {
      setInert(false);
      if (opener && document.contains(opener)) opener.focus();
    };
  }, []);

  function onKeyDown(e: KeyboardEvent) {
    if (e.key === "Escape") {
      e.stopPropagation();
      e.preventDefault();
      onClose?.();
      return;
    }
    if (e.key !== "Tab") return;
    const items = [...ref.current!.querySelectorAll<HTMLElement>(FOCUSABLE)].filter((el) => !el.hasAttribute("inert"));
    if (items.length === 0) {
      e.preventDefault();
      return;
    }
    const first = items[0];
    const last = items[items.length - 1];
    if (e.shiftKey && document.activeElement === first) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && document.activeElement === last) {
      e.preventDefault();
      first.focus();
    }
  }

  return (
    <div class="modal-layer" data-dialog-open>
      <div class="modal-backdrop" onClick={() => onClose?.()} />
      <div
        ref={ref}
        class={`modal modal--${variant}`}
        role="dialog"
        aria-modal="true"
        aria-labelledby={labelledBy}
        aria-describedby={describedBy}
        tabIndex={-1}
        onKeyDown={onKeyDown}
      >
        {children}
      </div>
    </div>
  );
}
