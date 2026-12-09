import { defineConfig } from 'astro/config';
import tailwind from '@astrojs/tailwind';

export default defineConfig({
  site: 'https://visical.app',
  integrations: [tailwind()],
  build: {
    assets: '_astro',
  },
});
