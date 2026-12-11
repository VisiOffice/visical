import type { APIRoute } from 'astro';
import { comparisons } from '../data/comparisons';

export const GET: APIRoute = () => {
  const today = new Date().toISOString().slice(0, 10);
  const urls = [
    { loc: 'https://visical.app/', priority: '1.0' },
    { loc: 'https://visical.app/docs', priority: '0.9' },
    { loc: 'https://visical.app/self-host', priority: '0.9' },
    { loc: 'https://visical.app/compare', priority: '0.8' },
    ...comparisons.map((c) => ({
      loc: `https://visical.app/compare/${c.slug}`,
      priority: '0.8',
    })),
    { loc: 'https://visical.app/privacy', priority: '0.3' },
    { loc: 'https://visical.app/terms', priority: '0.3' },
  ];

  const xml = `<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
${urls
  .map(
    (u) => `  <url>
    <loc>${u.loc}</loc>
    <lastmod>${today}</lastmod>
    <priority>${u.priority}</priority>
  </url>`,
  )
  .join('\n')}
</urlset>
`;

  return new Response(xml, {
    headers: { 'Content-Type': 'application/xml; charset=utf-8' },
  });
};
