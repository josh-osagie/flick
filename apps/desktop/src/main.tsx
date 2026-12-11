import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "./index.css";
import { App } from "./App";
import { MarketingApp } from "./MarketingApp";
import { IS_MARKETING_SITE } from "./lib/siteConfig";

const rootEl = document.getElementById("root");
if (rootEl) {
  createRoot(rootEl).render(
    <StrictMode>
      {IS_MARKETING_SITE ? <MarketingApp /> : <App />}
    </StrictMode>,
  );
}
