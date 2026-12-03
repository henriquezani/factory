/** How long ago an instant was: 42s, 3min 5s, 2h 10min. */
export function ago(iso: string | null | undefined, now = Date.now()): string {
  if (!iso) return "";
  const s = Math.max(0, Math.round((now - new Date(iso).getTime()) / 1000));
  if (s < 60) return `${s}s`;
  if (s < 3600) return `${Math.floor(s / 60)}min ${s % 60}s`;
  return `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}min`;
}

export function duration(ms: number): string {
  return ms >= 60000
    ? `${Math.floor(ms / 60000)}min ${Math.round((ms % 60000) / 1000)}s`
    : `${Math.round(ms / 1000)}s`;
}

export function money(usd: number | undefined): string {
  return `US$ ${(usd || 0).toFixed(2)}`;
}

export function plural(n: number, one: string, many: string): string {
  return `${n} ${n === 1 ? one : many}`;
}

/** A long span: 3d 4h, 2h 10min, 5min. */
export function span(ms: number): string {
  if (!ms) return "—";
  const min = Math.round(ms / 60000);
  if (min < 60) return `${min}min`;
  const h = Math.floor(min / 60);
  if (h < 24) return `${h}h ${min % 60}min`;
  return `${Math.floor(h / 24)}d ${h % 24}h`;
}
