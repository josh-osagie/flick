import { useCallback, useEffect, useState } from "react";

export type AppRoute = "landing" | "dashboard";

function parsePathname(pathname: string): AppRoute {
  return pathname.startsWith("/dashboard") ? "dashboard" : "landing";
}

function routeToPath(route: AppRoute): string {
  return route === "dashboard" ? "/dashboard" : "/";
}

export function useAppRoute(): [AppRoute, (next: AppRoute) => void] {
  const [route, setRoute] = useState<AppRoute>(() =>
    typeof window !== "undefined" ? parsePathname(window.location.pathname) : "landing",
  );

  useEffect(() => {
    const handlePopState = () => {
      setRoute(parsePathname(window.location.pathname));
    };
    window.addEventListener("popstate", handlePopState);
    return () => window.removeEventListener("popstate", handlePopState);
  }, []);

  const navigate = useCallback((next: AppRoute) => {
    const targetPath = routeToPath(next);
    if (window.location.pathname !== targetPath) {
      window.history.pushState({ route: next }, "", targetPath);
    }
    setRoute(next);
    window.scrollTo({ top: 0, behavior: "instant" as ScrollBehavior });
  }, []);

  return [route, navigate];
}
