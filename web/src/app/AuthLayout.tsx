import { Link, Outlet, useRouterState } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { Lockup, Mark } from "@/components/brand";
import { PaintingPanel } from "@/components/auth/PaintingPanel";
import { PanelScene } from "@/components/auth/PanelScene";
import { desktop } from "@/lib/desktop";

/**
 * Sign-in flows and onboarding: the form on the left of a white page, and on wide screens
 * a painting that moves a little on the right, with a short scene of the product over it. It stays mounted from one page to the next,
 * so only the form changes.
 */
export function AuthLayout() {
  const { t: a } = useTranslation("auth");
  const path = useRouterState({ select: (s) => s.location.pathname });
  if (desktop) return <DesktopAuthLayout />;
  return (
    <div className="grid min-h-dvh bg-surface min-[900px]:grid-cols-[minmax(0,1fr)_minmax(0,1fr)] xl:grid-cols-[minmax(0,46fr)_minmax(0,54fr)]">
      <div className="flex min-w-0 flex-col px-6 sm:px-10">
        <header className="flex h-[72px] shrink-0 items-center">
          <Link to="/" aria-label={a("opendeskHome")} className="-m-1 rounded-md p-1 text-fg outline-none focus-visible:shadow-[0_0_0_3px_var(--focus)]">
            <Lockup className="h-[19px]" />
          </Link>
        </header>
        <main className="flex flex-1 flex-col justify-start pt-[7vh] pb-10 min-[900px]:justify-center min-[900px]:pt-2">
          <div key={path} className="mx-auto w-full max-w-[384px] animate-rise-in motion-reduce:animate-none">
            <Outlet />
          </div>
        </main>
        <footer className="flex h-14 shrink-0 items-center justify-center gap-5 text-xs text-fg-4 min-[900px]:justify-start">
          <a href="https://opendesk.sh" className="transition-colors hover:text-fg-2">opendesk.sh</a>
          <a href="https://docs.opendesk.sh" className="transition-colors hover:text-fg-2">{a("docs")}</a>
          <a href="https://opendesk.sh/privacy" className="transition-colors hover:text-fg-2">{a("privacy")}</a>
        </footer>
      </div>
      <div className="sticky top-0 hidden h-dvh p-3 ps-0 min-[900px]:block">
        <PaintingPanel className="h-full">
          <PanelScene />
        </PaintingPanel>
      </div>
    </div>
  );
}

/**
 * The desktop app: an app window, not a web page. One quiet column on a plain surface,
 * the mark above it, nothing in the title bar but the window controls, and which server
 * this window is signed in to (with a way to change it) at the foot.
 */
function DesktopAuthLayout() {
  const { t } = useTranslation("shell");
  return (
    <div className="relative flex min-h-dvh flex-col bg-surface">
      <header aria-hidden className="window-drag h-12 shrink-0" />
      <main className="flex flex-1 flex-col items-center justify-center overflow-y-auto px-6 pb-6">
        <div className="w-full max-w-[340px] animate-rise-in motion-reduce:animate-none">
          <div className="group mb-6 flex justify-center">
            <Mark turn className="size-9 text-fg" />
          </div>
          <Outlet />
        </div>
      </main>
      <footer className="flex h-12 shrink-0 items-center justify-center gap-1.5 text-[12px] text-fg-4">
        <span className="mono">{location.host}</span>
        <span aria-hidden>·</span>
        <button type="button" onClick={() => desktop?.switchServer()} className="font-medium text-fg-3 transition-colors hover:text-fg">
          {t("desktop.changeServer")}
        </button>
      </footer>
    </div>
  );
}

export function AuthHeading({ title, subtitle }: { title: string; subtitle?: React.ReactNode }) {
  return (
    <div className="mb-7 desktop:mb-6 desktop:text-center">
      <h1 className="text-balance text-[28px] font-semibold leading-[34px] tracking-[-0.04em] text-fg desktop:text-[20px] desktop:leading-7 desktop:tracking-[-0.03em]">{title}</h1>
      {subtitle && <p className="mt-2 text-[13.5px] leading-[21px] text-fg-3 desktop:mt-1.5 desktop:text-[13px] desktop:leading-5">{subtitle}</p>}
    </div>
  );
}
