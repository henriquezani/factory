import { useEffect, useState, type ReactNode } from "react";
import { api, type FactoryInfo } from "./api";
import { icons } from "./components/icons";
import { Box } from "./components/ui";
import { LiveProvider, useLive } from "./live";
import { FactoryPage, tabs } from "./pages/FactoryPage";
import { InboxPage } from "./pages/InboxPage";
import { OverviewPage } from "./pages/OverviewPage";
import { Link, factoryHref, navigate, usePath } from "./router";

export default function App() {
  return (
    <LiveProvider>
      <Layout />
    </LiveProvider>
  );
}

function Layout() {
  const path = usePath();
  const factories = useLive(api.factories, "factories");
  const inbox = useLive(api.inbox, "inbox");
  const waiting = inbox.data?.items.length ?? 0;

  // The page of the old dashboard was /?factory=<name>.
  useEffect(() => {
    const old = new URLSearchParams(location.search).get("factory");
    if (path === "/" && old) navigate(factoryHref(old));
  }, [path]);

  const match = path.match(/^\/f\/([^/]+)(?:\/([^/]*))?/);
  const current = match ? decodeURIComponent(match[1]) : "";
  const tab = match?.[2] ?? "";
  const [sidebar, setSidebar] = useState(() => localStorage.getItem("factory-sidebar") !== "closed");
  const toggleSidebar = () => {
    localStorage.setItem("factory-sidebar", sidebar ? "closed" : "open");
    setSidebar(!sidebar);
  };

  let page;
  if (factories.error) page = <Box className="text-bad">{factories.error}</Box>;
  else if (!factories.data) page = null;
  else if (factories.data.length === 0)
    page = <Box className="text-bad">Nenhuma fábrica registrada: rode factory factories add &lt;diretório&gt;.</Box>;
  else if (path === "/inbox") page = <InboxPage />;
  else if (match) {
    const factory = factories.data.find((f) => f.name === current);
    page = factory ? (
      <FactoryPage factory={factory} tab={tab} />
    ) : (
      <Box className="text-bad">Nenhuma fábrica chamada {current}.</Box>
    );
  } else page = <OverviewPage />;

  const crumbs = match
    ? [current, tabs.find((t) => t.key === tab)?.label ?? ""]
    : [path === "/inbox" ? "Precisa de você" : "Visão geral"];

  return (
    <div className="flex min-h-screen">
      {sidebar && (
        <aside className="sticky top-0 flex h-screen w-60 shrink-0 flex-col gap-0.5 overflow-y-auto border-r border-line bg-sidebar px-2.5 py-3">
          <div className="mb-3 flex items-center gap-2 px-2">
            <Link href="/" className="flex items-center gap-2 font-semibold no-underline">
              <Badge>F</Badge>
              Fábrica
            </Link>
            <IconButton label="esconder a barra lateral" onClick={toggleSidebar} className="ml-auto">
              {icons.panel}
            </IconButton>
          </div>
          <NavItem href="/" active={path === "/"} icon={icons.overview}>
            Visão geral
          </NavItem>
          <NavItem href="/inbox" active={path === "/inbox"} icon={icons.inbox}>
            Precisa de você
            {waiting > 0 && <span className="ml-auto rounded-full bg-active px-1.5 text-xs font-medium">{waiting}</span>}
          </NavItem>
          <div className="mt-5 mb-1 px-2 text-xs font-medium text-muted">Fábricas</div>
          {(factories.data ?? []).map((f) => (
            <FactoryNav key={f.name} factory={f} current={f.name === current} tab={tab} />
          ))}
        </aside>
      )}
      <div className="min-w-0 flex-1">
        <header className="sticky top-0 z-10 flex h-12 items-center gap-2 border-b border-line bg-bg px-6">
          {!sidebar && (
            <IconButton label="mostrar a barra lateral" onClick={toggleSidebar} className="-ml-2">
              {icons.panel}
            </IconButton>
          )}
          {crumbs.map((crumb, i) => (
            <span key={i} className={i === crumbs.length - 1 ? "font-medium" : "text-muted"}>
              {i > 0 && <span className="mr-2 text-muted">/</span>}
              {crumb}
            </span>
          ))}
        </header>
        <main className="max-w-[1400px] px-6 pt-5 pb-10">{page}</main>
      </div>
    </div>
  );
}

const item = (active: boolean) =>
  `flex items-center gap-2.5 rounded-md px-2 py-1.5 no-underline hover:bg-active ${active ? "bg-active font-medium text-ink" : "text-ink/80"}`;

function NavItem({ href, active, icon, children }: { href: string; active: boolean; icon?: ReactNode; children: ReactNode }) {
  return (
    <Link href={href} aria-current={active ? "page" : undefined} className={item(active)}>
      {icon && <span className="text-muted">{icon}</span>}
      {children}
    </Link>
  );
}

/** A factory in the sidebar: its name, and its pages under it while open. */
function FactoryNav({ factory, current, tab }: { factory: FactoryInfo; current: boolean; tab: string }) {
  const [open, setOpen] = useState<boolean | null>(null);
  const expanded = open ?? current;
  return (
    <div>
      <div className="flex items-center rounded-md hover:bg-active">
        <Link
          href={factoryHref(factory.name)}
          onClick={() => setOpen(true)}
          className="flex min-w-0 flex-1 items-center gap-2.5 px-2 py-1.5 font-semibold no-underline"
        >
          <Badge>{factory.name.slice(0, 1).toUpperCase()}</Badge>
          <span className="truncate">{factory.name}</span>
          {factory.error && <span className="text-xs font-normal text-bad">(inválida)</span>}
        </Link>
        <IconButton
          label={`${expanded ? "fechar" : "abrir"} ${factory.name}`}
          onClick={() => setOpen(!expanded)}
          className={`mr-1 transition-transform ${expanded ? "" : "-rotate-90"}`}
        >
          {icons.chevron}
        </IconButton>
      </div>
      {expanded && (
        <div className="mb-1 grid gap-0.5 py-0.5">
          {tabs.map((t) => (
            <Link key={t.key} href={factoryHref(factory.name, t.key)} aria-current={current && t.key === tab ? "page" : undefined} className={`${item(current && t.key === tab)} pl-[42px]`}>
              {t.label}
            </Link>
          ))}
        </div>
      )}
    </div>
  );
}

function Badge({ children }: { children: ReactNode }) {
  return (
    <span aria-hidden="true" className="grid size-[18px] shrink-0 place-items-center rounded bg-accent text-[11px] font-bold text-accent-ink">
      {children}
    </span>
  );
}

function IconButton({ label, onClick, className = "", children }: { label: string; onClick: () => void; className?: string; children: ReactNode }) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      onClick={onClick}
      className={`grid size-7 cursor-pointer place-items-center rounded-md text-muted hover:bg-active hover:text-ink ${className}`}
    >
      {children}
    </button>
  );
}
