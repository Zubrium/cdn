import {
  Suspense,
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import {
  Link,
  NavLink,
  Outlet,
  useLocation,
} from "react-router-dom";
import {
  ChevronLeft,
  Database,
  Home,
  Image,
  Inbox,
  ClipboardList,
  Layers,
  LayoutTemplate,
  LayoutDashboard,
  LogOut,
  Menu,
  Settings,
  Blocks,
  History,
  ShieldCheck,
  ListTodo,
  Route,
  Code2,
} from "lucide-react";
import { useAuth } from "@/app/auth";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ThemeToggle } from "@/components/common/theme-toggle";
import { BrandSymbol } from "@/components/common/brand-symbol";
import { LoadingPage } from "@/components/common/page";
import { Button } from "@/components/ui/button";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip";
import { cn } from "@/lib/utils";
import { canManageAccess, canManageSchema, canManageMedia, canReadFormSchemas, canViewSubmissions, hasGroupAccess } from "@/lib/permissions";
import { api, getSyntheticDataMode, subscribeSyntheticDataMode } from "@/api";

const SIDEBAR_KEY = "we_admin_sidebar_collapsed";

interface NavItem {
  to: string;
  label: string;
  icon: typeof Home;
  end?: boolean;
  match?: (pathname: string) => boolean;
}

const homeNav: NavItem[] = [
  { to: "/", label: "Главная", icon: LayoutDashboard, end: true },
];

const filesNav: NavItem[] = [
  { to: "/media", label: "Файлы", icon: Image, match: (p) => p.startsWith("/media") },
];

const coordinatorNav: NavItem[] = [
  { to: "/coordinator/workflows", label: "Workflows", icon: ListTodo, match: (p) => p.startsWith("/coordinator/workflows") },
];

const routerNav: NavItem[] = [
  { to: "/router/routes", label: "Публичные маршруты", icon: Route, match: (p) => p.startsWith("/router/routes") },
];

const snapshotManagementNav: NavItem[] = [
  { to: "/site/pages", label: "Редактор страниц", icon: Layers, match: (p) => p.startsWith("/site/pages") },
  { to: "/site/templates", label: "Шаблоны страниц", icon: LayoutTemplate, match: (p) => p.startsWith("/site/templates") },
  { to: "/site/document-shell", label: "Оболочка сайта", icon: Code2, match: (p) => p === "/site/document-shell" },
  { to: "/snapshots/registry", label: "Реестр фичей", icon: Blocks, match: (p) => p.startsWith("/snapshots/registry") },
  { to: "/snapshots/tree", label: "Дерево снапшотов", icon: History, match: (p) => p.startsWith("/snapshots/tree") },
];

const siteReadNav: NavItem[] = [
  { to: "/site/pages", label: "Страницы", icon: Layers, match: (p) => p.startsWith("/site/pages") },
  { to: "/site/templates", label: "Шаблоны страниц", icon: LayoutTemplate, match: (p) => p.startsWith("/site/templates") },
  { to: "/site/document-shell", label: "Оболочка сайта", icon: Code2, match: (p) => p === "/site/document-shell" },
];

const accessNav: NavItem[] = [
  { to: "/access/users", label: "Доступы", icon: ShieldCheck, match: (p) => p.startsWith("/access") },
];

const settingsNav: NavItem[] = [
  { to: "/settings", label: "Настройки", icon: Settings, match: (p) => p.startsWith("/settings") },
];

const contentNav: NavItem[] = [
  { to: "/content", label: "Редактор", icon: Layers, match: (p) => p === "/content" || p.startsWith("/content/entities") || p === "/content/placements" },
];

const dataModelNav: NavItem[] = [
  { to: "/content/data-model", label: "Модель данных", icon: Database, match: (p) => p === "/content/data-model" || p.startsWith("/content/data-model/") },
];

const formSchemaNav: NavItem[] = [
  { to: "/forms", label: "Схемы", icon: ClipboardList, match: (p) => p.startsWith("/forms") },
];

const submissionsNav: NavItem[] = [
  { to: "/submissions", label: "Заявки", icon: Inbox, match: (p) => p.startsWith("/submissions") },
];

function Brand({ compact = false }: { compact?: boolean }) {
  return (
    <Link
      to="/"
      className={cn(
        "flex min-h-11 min-w-0 items-center gap-2 rounded-md focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
        compact && "size-11 justify-center",
      )}
      aria-label="ZUBRIUM — на главную"
    >
      <BrandSymbol className="size-8 text-sidebar-foreground" />
      {!compact && (
        <span className="min-w-0 leading-tight">
          <span className="block truncate text-sm font-semibold">ZUBRIUM</span>
        </span>
      )}
    </Link>
  );
}

function NavList({
  collapsed,
  onNavigate,
  items,
}: {
  collapsed: boolean;
  onNavigate?: () => void;
  items: NavItem[];
}) {
  const location = useLocation();
  return (
    <ul className="space-y-1">
      {items.map((item) => {
        const Icon = item.icon;
        const active = item.match
          ? item.match(location.pathname)
          : item.end
            ? location.pathname === item.to
            : location.pathname.startsWith(item.to);
        const currentParams = new URLSearchParams(location.search);
        const snapshotContext = !location.pathname.startsWith("/site/templates") && location.pathname !== "/site/document-shell" && currentParams.has("snapshot")
          ? new URLSearchParams({
            snapshot: currentParams.get("snapshot")!,
            ...(currentParams.get("page_id") ? { page_id: currentParams.get("page_id")! } : {}),
          })
          : null;
        const target = item.to.startsWith("/site/") && !item.to.startsWith("/site/templates") && item.to !== "/site/document-shell" && snapshotContext
          ? `${item.to}?${snapshotContext}`
          : item.to === "/content" && snapshotContext
            ? `${item.to}?${location.pathname.startsWith("/content") ? currentParams : snapshotContext}`
            : item.to;
        const link = (
          <NavLink
            to={target}
            end={item.end}
            onClick={onNavigate}
            data-active={active}
            className={cn(
              "sidebar-link",
              collapsed && "mx-auto size-11 justify-center gap-0 rounded-lg px-0",
            )}
            aria-current={active ? "page" : undefined}
          >
            <Icon className="h-4 w-4 shrink-0" aria-hidden="true" />
            <span
              className={cn(
                "min-w-0 overflow-hidden whitespace-nowrap transition-[max-width,opacity] duration-200 ease-in-out motion-reduce:transition-none",
                collapsed ? "max-w-0 opacity-0" : "max-w-[12.5rem] opacity-100",
              )}
            >
              {item.label}
            </span>
          </NavLink>
        );

        return (
          <li key={item.to}>
            {collapsed ? (
              <Tooltip>
                <TooltipTrigger asChild>{link}</TooltipTrigger>
                <TooltipContent side="right">{item.label}</TooltipContent>
              </Tooltip>
            ) : (
              link
            )}
          </li>
        );
      })}
    </ul>
  );
}

function NavSectionLabel({
  collapsed,
  children,
}: {
  collapsed: boolean;
  children: string;
}) {
  return (
    <div className="relative flex h-4 items-center px-3">
      <p
        aria-hidden={collapsed}
        className={cn(
          "truncate text-xs font-medium text-sidebar-muted transition-opacity duration-150 motion-reduce:transition-none",
          collapsed ? "opacity-0" : "opacity-100",
        )}
      >
        {children}
      </p>
      <span
        aria-hidden="true"
        className={cn(
          "absolute left-2 right-2 top-1/2 border-t border-sidebar-border transition-opacity duration-150 motion-reduce:transition-none",
          collapsed ? "opacity-100" : "opacity-0",
        )}
      />
    </div>
  );
}

function NavGroup({
  label,
  collapsed,
  items,
  onNavigate,
  className,
}: {
  label: string;
  collapsed: boolean;
  items: NavItem[];
  onNavigate?: () => void;
  className?: string;
}) {
  return (
    <div role="group" aria-label={label} className={className}>
      <NavSectionLabel collapsed={collapsed}>{label}</NavSectionLabel>
      <NavList collapsed={collapsed} items={items} onNavigate={onNavigate} />
    </div>
  );
}

function SidebarContent({
  collapsed,
  onNavigate,
  onToggleCollapsed,
}: {
  collapsed: boolean;
  onNavigate?: () => void;
  onToggleCollapsed?: () => void;
}) {
  const { principal, logout } = useAuth();
  const siteManager = canManageSchema(principal);
  const siteReader = hasGroupAccess(principal, "features", 1);
  const contentReader = hasGroupAccess(principal, "content", 1);
  const schemaReader = canReadFormSchemas(principal);
  const submissionReader = canViewSubmissions(principal);
  const fileReader = canManageMedia(principal);
  const coordinatorReader = hasGroupAccess(principal, "coordinator_jobs", 1);
  const shardingPermissions = useQuery({
    queryKey: ["sharding-permissions", principal?.id],
    queryFn: ({ signal }) => api.coordinator.sharding.permissions(signal),
    enabled: Boolean(principal?.id), retry: false, staleTime: 15000,
  });
  const shardingReader = Boolean(shardingPermissions.data?.enabled && [
    shardingPermissions.data.monitoring, shardingPermissions.data.shards, shardingPermissions.data.balancing,
    shardingPermissions.data.resources, shardingPermissions.data.coordinator, shardingPermissions.data.audit,
  ].some((group) => group.read || group.write));
  const accessManager = canManageAccess(principal);
  const logoutButton = (
    <Button
      variant="ghost"
      size={collapsed ? "icon" : "sm"}
      onClick={() => logout()}
      className={cn(
        "rounded-xl text-sidebar-muted hover:text-sidebar-foreground",
        collapsed ? "mx-auto size-11 px-0" : "min-w-0 flex-1 justify-start",
      )}
      aria-label="Выйти"
    >
      <LogOut className="size-4" />
      {!collapsed && <span>Выйти</span>}
    </Button>
  );
  return (
    <div className="flex h-full min-h-0 flex-col">
      <div
        className={cn("flex h-14 shrink-0 items-center justify-start border-b border-sidebar-border px-4", collapsed && "px-2.5")}
      >
        <Brand compact={collapsed} />
      </div>

      <nav
        className={cn("flex-1 overflow-y-auto px-3.5 pb-3 pt-4 thin-scrollbar", collapsed && "px-2.5")}
        aria-label="Основная навигация"
      >
        <NavGroup label="Обзор" collapsed={collapsed} items={homeNav} onNavigate={onNavigate} />
        {(contentReader || siteManager) && <NavGroup
          label="Контент"
          collapsed={collapsed}
          items={[...(contentReader ? contentNav : []), ...(siteManager ? dataModelNav : [])]}
          onNavigate={onNavigate}
          className="mt-3"
        />}
        {(schemaReader || submissionReader) && (
          <NavGroup
            label="Формы"
            collapsed={collapsed}
            items={[...(schemaReader ? formSchemaNav : []), ...(submissionReader ? submissionsNav : [])]}
            onNavigate={onNavigate}
            className="mt-3"
          />
        )}
        {fileReader && <NavGroup label="Файлы" collapsed={collapsed} items={filesNav} onNavigate={onNavigate} className="mt-3" />}
        {(coordinatorReader || shardingReader) && <NavGroup label="Coordinator" collapsed={collapsed} items={[
          ...(coordinatorReader ? coordinatorNav : []),
          ...(shardingReader ? [{ to: "/coordinator/sharding", label: "Шарды", icon: Database, match: (p: string) => p.startsWith("/coordinator/sharding") }] : []),
        ]} onNavigate={onNavigate} className="mt-3" />}
        {hasGroupAccess(principal, "router_routes", 1) && <NavGroup label="Маршрутизация" collapsed={collapsed} items={routerNav} onNavigate={onNavigate} className="mt-3" />}
        {siteManager && (
          <NavGroup label="Управление" collapsed={collapsed} items={snapshotManagementNav} onNavigate={onNavigate} className="mt-3" />
        )}
        {siteReader && !siteManager && <NavGroup label="Страницы" collapsed={collapsed} items={siteReadNav} onNavigate={onNavigate} className="mt-3" />}
        {siteReader && <NavGroup label="Система" collapsed={collapsed} items={settingsNav} onNavigate={onNavigate} className="mt-3" />}
        {accessManager && <NavGroup label="Администрирование" collapsed={collapsed} items={accessNav} onNavigate={onNavigate} className="mt-3" />}
      </nav>

      <div className={cn("shrink-0 border-t border-sidebar-border", collapsed ? "p-2.5" : "p-3")}>
        {principal && (
          <div className={cn("flex gap-1", collapsed ? "flex-col items-center" : "items-center justify-between")}>
            {collapsed && <ThemeToggle collapsed className="size-11 text-sidebar-muted hover:text-sidebar-foreground" />}
            {collapsed ? (
              <Tooltip>
                <TooltipTrigger asChild>{logoutButton}</TooltipTrigger>
                <TooltipContent side="right">Выйти</TooltipContent>
              </Tooltip>
            ) : logoutButton}
            {!collapsed && <ThemeToggle className="text-sidebar-muted hover:text-sidebar-foreground" />}
            {onToggleCollapsed && (
              <Tooltip>
                <TooltipTrigger asChild>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon"
                    onClick={onToggleCollapsed}
                    aria-label={collapsed ? "Развернуть навигацию" : "Свернуть навигацию"}
                    aria-expanded={!collapsed}
                    className="size-11 shrink-0 rounded-xl text-sidebar-muted hover:text-sidebar-foreground"
                  >
                    <ChevronLeft className={cn("size-4 transition-transform duration-200 ease-in-out motion-reduce:transition-none", collapsed && "rotate-180")} aria-hidden="true" />
                  </Button>
                </TooltipTrigger>
                <TooltipContent side={collapsed ? "right" : "top"}>
                  {collapsed ? "Развернуть навигацию" : "Свернуть навигацию"}
                </TooltipContent>
              </Tooltip>
            )}
          </div>
        )}
      </div>
    </div>
  );
}

export function AppShell() {
  const location = useLocation();
  const { status } = useAuth();
  const queryClient = useQueryClient();
  const isSyntheticData = useSyncExternalStore(
    subscribeSyntheticDataMode,
    getSyntheticDataMode,
    getSyntheticDataMode,
  );
  const routeCanvas = location.pathname.startsWith("/site/pages") || location.pathname.startsWith("/site/templates") || location.pathname === "/site/document-shell" || location.pathname === "/content/data-model" || location.pathname.startsWith("/content/data-model/");
  const [collapsed, setCollapsed] = useState(() => {
    try {
      return window.localStorage.getItem(SIDEBAR_KEY) === "true";
    } catch {
      return false;
    }
  });
  const [mobileOpen, setMobileOpen] = useState(false);
  const mobileMenuButton = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    if (status !== "authenticated") return;
    const controller = new AbortController();
    let source: EventSource | null = null;
    const refreshOperationQueries = () => {
      void Promise.all([
        queryClient.invalidateQueries({ queryKey: ["website", "snapshots"] }),
        queryClient.invalidateQueries({ queryKey: ["site", "snapshot-choices"] }),
        queryClient.invalidateQueries({ queryKey: ["site", "feature-import"] }),
        queryClient.invalidateQueries({ queryKey: ["media"] }),
      ]);
    };
    void fetch("/api/admin/notifications", {
      method: "HEAD",
      credentials: "same-origin",
      cache: "no-store",
      signal: controller.signal,
    }).then((response) => {
      if (!response.ok || controller.signal.aborted) return;
      source = new EventSource("/api/admin/notifications", { withCredentials: true });
      source.onopen = refreshOperationQueries;
      source.addEventListener("snapshot.state_changed", refreshOperationQueries);
      source.addEventListener("feature_import.state_changed", refreshOperationQueries);
      source.addEventListener("media_rendition.state_changed", refreshOperationQueries);
    }).catch(() => undefined);
    return () => {
      controller.abort();
      source?.close();
    };
  }, [queryClient, status]);

  useEffect(() => {
    setMobileOpen(false);
  }, [location.pathname]);

  useEffect(() => {
    try {
      window.localStorage.setItem(SIDEBAR_KEY, String(collapsed));
    } catch {
      // ignore persistence failures
    }
  }, [collapsed]);

  useEffect(() => {
    document.documentElement.classList.toggle("admin-route-canvas", routeCanvas);
    return () => document.documentElement.classList.remove("admin-route-canvas");
  }, [routeCanvas]);

  return (
    <div className={`flex bg-background ${routeCanvas ? "h-dvh min-h-0 overflow-hidden" : "min-h-dvh"}`}>
      <a
        href="#main-content"
        onClick={(event) => {
          event.preventDefault();
          document.getElementById("main-content")?.focus();
        }}
        className="sr-only z-50 rounded-md bg-primary px-3 py-2 text-sm text-primary-foreground focus:not-sr-only focus:fixed focus:left-3 focus:top-3"
      >
        Перейти к содержимому
      </a>

      <aside
        className={cn(
          "relative sticky top-0 hidden h-dvh shrink-0 border-r border-sidebar-border bg-sidebar text-sidebar-foreground transition-[width] duration-200 ease-in-out motion-reduce:transition-none lg:flex lg:flex-col",
          collapsed ? "w-[var(--sidebar-collapsed)]" : "w-[var(--sidebar-width)]",
        )}
      >
        <SidebarContent collapsed={collapsed} onToggleCollapsed={() => setCollapsed((value) => !value)} />
      </aside>

      <Sheet open={mobileOpen} onOpenChange={setMobileOpen}>
        <SheetContent
          side="left"
          onCloseAutoFocus={(event) => {
            event.preventDefault();
            mobileMenuButton.current?.focus();
          }}
          className="w-[85%] max-w-[19rem] border-sidebar-border bg-sidebar p-0 text-sidebar-foreground"
        >
          <SheetHeader className="sr-only">
            <SheetTitle>Меню</SheetTitle>
            <SheetDescription>Переход к разделам панели управления.</SheetDescription>
          </SheetHeader>
          <SidebarContent
            collapsed={false}
            onNavigate={() => setMobileOpen(false)}
          />
        </SheetContent>
      </Sheet>

      <div className="fixed left-3 top-3 z-40 lg:hidden">
        <Tooltip>
          <TooltipTrigger asChild>
            <Button
              ref={mobileMenuButton}
              variant="outline"
              size="icon"
              className="size-11 rounded-xl border-border/80 bg-background/90 shadow-sm backdrop-blur-sm"
              onClick={() => setMobileOpen(true)}
              aria-label="Открыть меню"
            >
              <Menu />
            </Button>
          </TooltipTrigger>
          <TooltipContent side="right">Открыть меню</TooltipContent>
        </Tooltip>
      </div>

      <div className="flex min-w-0 flex-1 flex-col">
        {isSyntheticData && (
          <div role="status" className="border-b border-border bg-muted py-2 pl-16 pr-4 text-center text-xs text-muted-foreground lg:pl-4 lg:pr-4">
            Данные сайта, контента и форм демонстрационные; изменения не сохраняются.
          </div>
        )}
        <main
          id="main-content"
          tabIndex={-1}
          className={`min-w-0 flex-1 pt-14 focus-visible:outline-none lg:pt-0 ${routeCanvas ? "min-h-0 overflow-hidden" : ""}`}
        >
          <Suspense fallback={<LoadingPage />}>
            <Outlet />
          </Suspense>
        </main>
      </div>
    </div>
  );
}
