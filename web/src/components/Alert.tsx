// Alert (GIT-7 spec §6.6/§11): danger uses role="alert", info/warning role="status".
import type { ComponentChildren } from "preact";
import { useEffect, useRef } from "preact/hooks";
import { AlertIcon, InfoIcon } from "./icons";

interface Props {
  variant: "info" | "warning" | "danger";
  title?: ComponentChildren;
  titleId?: string;
  focusTitle?: boolean;
  children?: ComponentChildren;
  actions?: ComponentChildren;
}

export function Alert({ variant, title, titleId, focusTitle, children, actions }: Props) {
  const titleRef = useRef<HTMLParagraphElement>(null);
  useEffect(() => {
    if (focusTitle) titleRef.current?.focus();
  }, []);
  return (
    <div class={`alert alert--${variant}`} role={variant === "danger" ? "alert" : "status"}>
      <span class="alert__icon">{variant === "info" ? <InfoIcon /> : <AlertIcon />}</span>
      <div class="alert__body">
        {title && (
          <p
            class="alert__title"
            id={titleId}
            tabIndex={focusTitle ? -1 : undefined}
            ref={titleRef}
          >
            {title}
          </p>
        )}
        {children && <div class="alert__text">{children}</div>}
        {actions && <div class="alert__actions">{actions}</div>}
      </div>
    </div>
  );
}
