import type { ButtonHTMLAttributes, ReactNode } from "react";

type Variant = "default" | "primary" | "danger";

const variants: Record<Variant, string> = {
  default: "border-line bg-card text-ink",
  primary: "border-accent bg-accent text-accent-ink",
  danger: "border-bad bg-card text-bad",
};

export function Button({
  variant = "default",
  className = "",
  ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & { variant?: Variant }) {
  return (
    <button
      type="button"
      className={`cursor-pointer rounded-md border px-2.5 py-1 disabled:cursor-not-allowed disabled:opacity-45 ${variants[variant]} ${className}`}
      {...props}
    />
  );
}

export function Box({ children, className = "" }: { children: ReactNode; className?: string }) {
  return <div className={`rounded-lg border border-line bg-card px-3.5 py-3 ${className}`}>{children}</div>;
}

export function Tag({ children }: { children: ReactNode }) {
  return <span className="inline-block rounded-full border border-line bg-subtle px-2 text-xs">{children}</span>;
}

export function Section({ title, children }: { title: ReactNode; children: ReactNode }) {
  return (
    <section>
      <h2 className="mb-2 text-[15px] font-semibold">{title}</h2>
      {children}
    </section>
  );
}

export function Pre({ children }: { children: ReactNode }) {
  return (
    <pre className="mt-1.5 max-h-[420px] overflow-auto rounded-md bg-subtle p-2 text-xs whitespace-pre-wrap">{children}</pre>
  );
}

export function External({ href, children }: { href: string; children: ReactNode }) {
  return (
    <a href={href} target="_blank" rel="noopener">
      {children}
    </a>
  );
}

/** Text with its URLs turned into links. */
export function Linkify({ text }: { text: string }) {
  const parts = text.split(/(https?:\/\/[^\s<]+)/g);
  return (
    <>
      {parts.map((part, i) =>
        i % 2 === 1 ? (
          <External key={i} href={part}>
            {part}
          </External>
        ) : (
          part
        ),
      )}
    </>
  );
}

export const table = "w-full border-collapse overflow-hidden rounded-lg border border-line bg-card";
export const th = "border-b border-line px-2.5 py-1.5 text-left text-xs font-semibold text-muted";
export const td = "border-b border-line px-2.5 py-1.5 text-left align-top";
export const input = "rounded-md border border-line bg-card px-2 py-1 text-ink";
