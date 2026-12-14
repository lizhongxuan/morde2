import type { HTMLAttributes, ReactNode } from 'react';

type NoticeProps = HTMLAttributes<HTMLDivElement> & { children: ReactNode; inline?: boolean };

export function FloatingError({ children, className = '', role = 'alert', inline = false, ...props }: NoticeProps) {
  // Kept as a compatibility prop while callers migrate; page errors always stay with their content.
  void inline;
  return <div {...props} className={`toast-error-notice ${className}`.trim()} role={role}>{children}</div>;
}

export function FloatingNotice({ children, className = '', role = 'status', ...props }: NoticeProps) {
  return <div {...props} className={`notice ${className}`.trim()} role={role}>{children}</div>;
}
