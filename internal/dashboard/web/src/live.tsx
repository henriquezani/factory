import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from "react";

/** How often the page reads again when the browser has no EventSource. */
export const POLL_MS = 5000;

const Version = createContext(0);

/**
 * Counts the dashboard's change events (Server-Sent Events from
 * /api/events): every view that reads the API reads again on each.
 */
export function LiveProvider({ children }: { children: ReactNode }) {
  const [version, setVersion] = useState(0);
  useEffect(() => {
    const bump = () => setVersion((v) => v + 1);
    if (typeof EventSource === "undefined") {
      const timer = setInterval(bump, POLL_MS);
      return () => clearInterval(timer);
    }
    const events = new EventSource("/api/events");
    events.addEventListener("change", bump);
    return () => events.close();
  }, []);
  return <Version.Provider value={version}>{children}</Version.Provider>;
}

export interface Live<T> {
  data: T | null;
  error: string;
  reload: () => Promise<void>;
}

/** Reads fetcher now, on every change event and whenever key changes. */
export function useLive<T>(fetcher: () => Promise<T>, key: string): Live<T> {
  const version = useContext(Version);
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState("");
  const read = useCallback(fetcher, [key]);
  const reload = useCallback(async () => {
    try {
      setData(await read());
      setError("");
    } catch (e) {
      setError((e as Error).message);
    }
  }, [read]);
  useEffect(() => {
    setData(null);
  }, [key]);
  useEffect(() => {
    reload();
  }, [reload, version]);
  return { data, error, reload };
}
