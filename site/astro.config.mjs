// @ts-check
import { defineConfig } from 'astro/config';
import sitemap from '@astrojs/sitemap';

// The guide lives at the root of its own subdomain: set `site`, never `base`.
export default defineConfig({
  site: 'https://fwcheck.larmic.de',
  trailingSlash: 'ignore',
  // Code colours come from own tokens (src/styles/werkstatt.css), the same dark panel in light and dark mode
  markdown: { shikiConfig: { theme: 'css-variables' } },
  integrations: [sitemap()],
});
