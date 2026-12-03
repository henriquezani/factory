import { useEffect, useState, type AnchorHTMLAttributes } from "react";

// The page routes in the browser: the server answers index.html for any
// path outside /api/.

const listeners = new Set<() => void>();

export function navigate(path: string) {
  if (path !== location.pathname + location.search) history.pushState(null, "", path);
  listeners.forEach((listener) => listener());
}

/** The current path, kept up to date with navigate and the back button. */
export function usePath(): string {
  const [path, setPath] = useState(location.pathname);
  useEffect(() => {
    const update = () => setPath(location.pathname);
    listeners.add(update);
    window.addEventListener("popstate", update);
    return () => {
      listeners.delete(update);
      window.removeEventListener("popstate", update);
    };
  }, []);
  return path;
}

export function Link({ href, onClick, ...props }: AnchorHTMLAttributes<HTMLAnchorElement> & { href: string }) {
  return (
    <a
      href={href}
      onClick={(event) => {
        onClick?.(event);
        if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) return;
        event.preventDefault();
        navigate(href);
      }}
      {...props}
    />
  );
}

export const factoryHref = (name: string, tab = "") =>
  `/f/${encodeURIComponent(name)}${tab ? `/${tab}` : ""}`;
