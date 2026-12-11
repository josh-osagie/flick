/// <reference types="vite/client" />

interface ImportMetaEnv {
  readonly VITE_SITE_MODE?: string;
  readonly VITE_RELEASES_BASE_URL?: string;
}

interface ImportMeta {
  readonly env: ImportMetaEnv;
}
