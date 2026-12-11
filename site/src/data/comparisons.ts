export interface ComparisonRow {
  feature: string;
  visical: string;
  competitor: string;
  winner?: 'visical' | 'competitor' | 'tie';
}

export interface ComparisonSpec {
  slug: string;
  name: string;
  category: string;
  selfHostable: boolean;
  headline: string;
  seoTitle: string;
  summary: string;
  seoDescription: string;
  pullSize?: {
    competitorLabel: string;
    competitorMb: number;
    diskLabel: string;
    ramLabel: string;
    ramMb: number;
    ramNote: string;
  };
  pricingHighlight: {
    visical: string;
    competitor: string;
  };
  keyDifferences: {
    title: string;
    body: string;
  }[];
  table: ComparisonRow[];
  whenChooseVisiCal: string[];
  whenChooseCompetitor: string[];
}

export const comparisons: ComparisonSpec[] = [
  {
    slug: 'cal-com',
    name: 'Cal.com',
    category: 'Open-source scheduling',
    selfHostable: true,
    headline: 'VisiCal vs Cal.com',
    seoTitle: 'VisiCal vs Cal.com — 200× Smaller, No CLA, AGPL-3.0',
    summary:
      'A 19 MB static binary that runs on ~5 MB RAM under AGPL-3.0 with no CLA—versus a 1.7 GB Next.js monorepo with a contributor relicensing agreement and enterprise feature gates.',
    seoDescription:
      'Compare VisiCal vs Cal.com: ~8 MB vs 1.7 GB Docker pull, ~5 MB vs 4 GB RAM, AGPL-3.0 with no CLA, Outlook secondary calendars, Slots, and API/CLI/MCP parity.',
    pullSize: {
      competitorLabel: '~1.7 GB',
      competitorMb: 1700,
      diskLabel: '~3.0 GB+',
      ramLabel: '4 GB',
      ramMb: 4096,
      ramNote: '2 GB min; source builds OOM',
    },
    pricingHighlight: {
      visical: '$0 self-hosted (every feature) · $3.50/user/mo hosted (includes Visi Office: spreadsheets, docs, decks, drive & e-sign)',
      competitor: 'Self-host core free (enterprise gates) · $15/user/mo Teams hosted',
    },
    keyDifferences: [
      {
        title: '~200× smaller self-hosting footprint',
        body: 'Cal.com pulls ~1.53 GB for its Next.js image plus PostgreSQL (~1.7 GB compressed, 3 GB+ on disk) and recommends 4 GB RAM. VisiCal ships as one FROM scratch image (~8 MB pull, 19 MB binary + 0.5 MB UI) with SQLite baked in and ~5 MB idle RAM—small enough for a $15 Raspberry Pi Zero or a 10-year-old laptop.',
      },
      {
        title: 'AGPL-3.0 with no CLA—and no paywalled code',
        body: 'Cal.com requires a Contributor License Agreement that lets the company relicense contributions commercially, and gates many self-hosted features behind an enterprise license key. VisiCal has no CLA and zero feature paywalls in the codebase.',
      },
      {
        title: 'Runtime configuration instead of build-time lock-in',
        body: 'Self-hosting Cal.com on a custom domain often means rebuilding the heavy Next.js bundle when NEXT_PUBLIC_* URLs change. VisiCal reads VISICAL_PUBLIC_URL and every setting purely at runtime.',
      },
      {
        title: 'One availability engine + full API/CLI/MCP parity',
        body: 'VisiCal runs the exact same 13 KB Odin WebAssembly engine for slot display and atomic booking confirmation across primary and secondary Google & Outlook calendars—and generates its CLI and MCP tools directly from one OpenAPI spec.',
      },
    ],
    table: [
      { feature: 'Docker pull (app + DB)', visical: '~8 MB (FROM scratch)', competitor: '~1.7 GB (app + Postgres)', winner: 'visical' },
      { feature: 'On-disk footprint', visical: '~20 MB', competitor: '~3.0 GB+', winner: 'visical' },
      { feature: 'Recommended RAM', visical: '128 MB (~5 MB idle)', competitor: '4 GB (2 GB min)', winner: 'visical' },
      { feature: 'Default database', visical: 'SQLite built in (Postgres optional)', competitor: 'PostgreSQL 14+ required', winner: 'visical' },
      { feature: 'License & CLA', visical: 'AGPL-3.0 · Apache-2.0 SDKs · No CLA', competitor: 'AGPL-3.0 + CLA + EE folders', winner: 'visical' },
      { feature: 'Keyboard-first calendar client', visical: 'Built in (NLP, Local Time, 2-way sync)', competitor: 'Scheduling layer only', winner: 'visical' },
      { feature: 'Routing forms & workflows', visical: 'Built in (email, Twilio SMS, webhooks)', competitor: 'Built in (some features gated)', winner: 'tie' },
      { feature: 'Runtime domain changes', visical: 'Env var (VISICAL_PUBLIC_URL)', competitor: 'Often requires Next.js rebuild', winner: 'visical' },
      { feature: 'Drag-to-paste Slots for email', visical: 'Built in (1-click booking links)', competitor: 'Not built in', winner: 'visical' },
      { feature: 'Outlook secondary calendars', visical: 'First-class Graph calendarView', competitor: 'Historically flaky / bug-prone', winner: 'visical' },
      { feature: 'API / CLI / MCP parity', visical: 'Single OpenAPI, tested on CI', competitor: 'REST API v2 (no native CLI/MCP)', winner: 'visical' },
      { feature: 'App marketplace & video integrations', visical: 'Focused core + webhooks', competitor: 'Large app store (Zoom, HubSpot, etc.)', winner: 'competitor' },
      { feature: 'Hosted pricing', visical: '$3.50/user/mo (includes Visi Office: spreadsheets, docs, decks, drive & e-sign)', competitor: '$15/user/mo (Teams, scheduling only)', winner: 'visical' },
    ],
    whenChooseVisiCal: [
      'You want to self-host on a $4 VPS, a Raspberry Pi, or an old laptop without babysitting 4 GB RAM and Next.js builds.',
      'You care about AGPL-3.0 with no CLA and zero paywalled enterprise folders.',
      'You want reliable Outlook + Google secondary calendar conflict checks and two-way move awareness.',
      'You want Vimcal-style drag-to-paste Slots for email plus first-class CLI & MCP agent tooling.',
    ],
    whenChooseCompetitor: [
      'You already depend on Cal.com’s large third-party app store (Salesforce, HubSpot, third-party video plugins) today.',
      'You need mature multi-host round-robin and paid Stripe booking in production immediately (scheduled for VisiCal Release 2).',
    ],
  },
  {
    slug: 'calendly',
    name: 'Calendly',
    category: 'Proprietary SaaS scheduling',
    selfHostable: false,
    headline: 'VisiCal vs Calendly',
    seoTitle: 'VisiCal vs Calendly — Open Source & $3.50/user/mo Suite',
    summary:
      'Open-source scheduling you can self-host for free—or run hosted for $3.50/user/month with spreadsheets, docs, decks, drive & e-sign—instead of $10–$16/seat/month closed SaaS.',
    seoDescription:
      'Compare VisiCal vs Calendly: free AGPL-3.0 self-hosting or $3.50/user/mo hosted with Visi Office, custom domains included, email Slots, and MCP agent control.',
    pricingHighlight: {
      visical: '$0 self-hosted · $3.50/user/mo hosted (includes spreadsheets, docs, decks, drive & e-sign)',
      competitor: '$10–$16/seat/mo (Standard & Teams) · Closed source, no self-hosting',
    },
    keyDifferences: [
      {
        title: 'Own your stack—or pay $3.50/user/mo for an entire office suite',
        body: 'Calendly charges $10–$16 per seat per month just for scheduling links. VisiCal is free forever to self-host under AGPL-3.0, and hosted VisiCal comes bundled with Visi Office (spreadsheets, docs, decks, drive & e-sign) for $3.50/user/month billed annually.',
      },
      {
        title: 'Clean root links & zero branding included',
        body: 'Share visical.app/yourname/30min or connect your own custom domain with zero VisiCal branding—without upgrading to a higher tier.',
      },
      {
        title: 'Offer times in email without sending a cold link',
        body: 'Drag across open hours in Slots to paste crisp, one-click bookable times directly into an email when dropping a scheduling link feels impersonal.',
      },
      {
        title: 'Move the meeting in your calendar—VisiCal follows',
        body: 'Drag a booked meeting to a new time or delete it right inside Google Calendar or Outlook. VisiCal updates the booking, fires signed webhooks, and emails an updated .ics invite automatically.',
      },
    ],
    table: [
      { feature: 'Open source & self-hostable', visical: 'Yes (AGPL-3.0, 19 MB binary)', competitor: 'No (closed SaaS only)', winner: 'visical' },
      { feature: 'Hosted pricing', visical: '$3.50/user/mo (includes Visi Office: spreadsheets, docs, decks, drive & e-sign)', competitor: '$10–$16/seat/mo (scheduling only)', winner: 'visical' },
      { feature: 'Custom domain / no branding', visical: 'Included (self-host & hosted)', competitor: 'Paid tier / limited domain support', winner: 'visical' },
      { feature: 'Drag-to-paste email Slots', visical: 'Built in (1-click booking links)', competitor: 'Basic poll / extension workflow', winner: 'visical' },
      { feature: 'Host moves event in calendar', visical: 'Auto-updates booking & sends .ics', competitor: 'Limited two-way reschedule behavior', winner: 'visical' },
      { feature: 'Bookable non-person resources', visical: 'Built in (units, rooms, delivery slots)', competitor: 'Requires workaround user seats', winner: 'visical' },
      { feature: 'Keyboard-first calendar client', visical: 'Built in (NLP, Local Time, 2-way sync)', competitor: 'Scheduling layer only', winner: 'visical' },
      { feature: 'Routing forms & SMS workflows', visical: 'Built in (email, BYO Twilio SMS, webhooks)', competitor: 'Higher paid tiers only', winner: 'visical' },
      { feature: 'Embeddable React SDKs + webhooks', visical: 'Apache-2.0 @visioffice/booking & calendar + HMAC webhooks', competitor: 'JS widget + paid webhook tiers', winner: 'visical' },
      { feature: 'CLI & MCP server for AI agents', visical: 'Built in with read/propose/act tokens', competitor: 'No native CLI or MCP server', winner: 'visical' },
      { feature: 'Enterprise CRM integrations', visical: 'Webhooks + OpenAPI', competitor: 'Mature native Salesforce/Marketo apps', winner: 'competitor' },
    ],
    whenChooseVisiCal: [
      'You are tired of paying $12–$16/seat/month just so teammates can share booking links.',
      'You want to self-host scheduling on your own infrastructure or embed booking into your own product.',
      'You want clean root links, drag-to-paste Slots for email, and full API/CLI/MCP automation.',
    ],
    whenChooseCompetitor: [
      'Your sales org is deeply locked into Calendly’s native Salesforce/Marketo routing and enterprise governance suite.',
    ],
  },
  {
    slug: 'easy-appointments',
    name: 'Easy!Appointments',
    category: 'Open-source PHP scheduling',
    selfHostable: true,
    headline: 'VisiCal vs Easy!Appointments',
    seoTitle: 'VisiCal vs Easy!Appointments — 1 Binary, Outlook Sync',
    summary:
      'A single 19 MB static binary with built-in SQLite, Microsoft 365 + Google sync, React embedding, and MCP—versus a classic PHP + Apache + MySQL stack.',
    seoDescription:
      'Compare VisiCal vs Easy!Appointments: ~8 MB single binary with SQLite vs ~320 MB PHP + MySQL, native Microsoft 365 Graph sync, React SDK, and CLI/MCP.',
    pullSize: {
      competitorLabel: '~320 MB',
      competitorMb: 320,
      diskLabel: '~900 MB',
      ramLabel: '512 MB',
      ramMb: 512,
      ramNote: 'PHP-Apache + MariaDB',
    },
    pricingHighlight: {
      visical: '$0 self-hosted (AGPL-3.0) · $3.50/user/mo hosted (with spreadsheets, docs, decks, drive & e-sign)',
      competitor: '$0 self-hosted (GPL-3.0) · No official managed SaaS',
    },
    keyDifferences: [
      {
        title: '1 container (~8 MB pull) vs PHP-Apache + MySQL (~320 MB)',
        body: 'Easy!Appointments is one of the lighter traditional schedulers, yet it still requires PHP, Apache, and a separate MySQL or MariaDB container (~900 MB on disk). VisiCal ships as one static binary with SQLite baked in—~40× smaller pull and ~5 MB idle RAM.',
      },
      {
        title: 'First-class Microsoft 365 & secondary calendar sync',
        body: 'Easy!Appointments focuses primarily on Google Calendar and CalDAV sync. VisiCal treats Microsoft Graph as a first-class citizen, querying both primary and secondary Outlook calendars via calendarView so work and personal events never collide.',
      },
      {
        title: 'Modern Apache-2.0 React embeds + Vimcal-style Slots',
        body: 'Drop <Booking /> (~25 KB gzipped) or <CalendarWorkspace /> directly into React apps or embed via iframe with your CSS variables, or drag open slots to paste one-click bookable times into an email.',
      },
      {
        title: 'Built for agents and product platforms from day one',
        body: 'One OpenAPI 3.1 contract powers the web UI, CLI, and MCP server with scoped read/propose/act tokens, HMAC-signed replayable webhooks, and full audit history.',
      },
    ],
    table: [
      { feature: 'Docker pull (app + DB)', visical: '~8 MB (1 container)', competitor: '~320 MB (PHP-Apache + MariaDB)', winner: 'visical' },
      { feature: 'On-disk footprint', visical: '~20 MB', competitor: '~900 MB', winner: 'visical' },
      { feature: 'Recommended RAM', visical: '128 MB (~5 MB idle)', competitor: '512 MB', winner: 'visical' },
      { feature: 'Required database', visical: 'None (SQLite built in)', competitor: 'MySQL / MariaDB required', winner: 'visical' },
      { feature: 'Google & Microsoft 365 sync', visical: 'Both first-class + secondary cals', competitor: 'Google + CalDAV (no native Graph)', winner: 'visical' },
      { feature: 'Drag-to-paste email Slots', visical: 'Built in', competitor: 'Not built in', winner: 'visical' },
      { feature: 'React SDK & signed webhooks', visical: '@visioffice/booking + HMAC webhooks', competitor: 'Iframe embed + REST API', winner: 'visical' },
      { feature: 'CLI & MCP server', visical: 'Built in (100% API parity)', competitor: 'Not built in', winner: 'visical' },
      { feature: 'Service / provider storefront UI', visical: 'Event types & bookable resources', competitor: 'Mature salon/clinic service catalog', winner: 'competitor' },
    ],
    whenChooseVisiCal: [
      'You want a single modern binary with zero PHP/MySQL ops overhead.',
      'You need reliable Microsoft 365 / Outlook sync alongside Google Calendar.',
      'You want modern React embedding, Slots email picking, or CLI/MCP agent automation.',
    ],
    whenChooseCompetitor: [
      'You run a local brick-and-mortar clinic, salon, or shop that wants a traditional PHP multi-service + customer directory storefront out of the box.',
    ],
  },
  {
    slug: 'rallly',
    name: 'Rallly',
    category: 'Open-source meeting polls',
    selfHostable: true,
    headline: 'VisiCal vs Rallly',
    seoTitle: 'VisiCal vs Rallly — Live Calendar Sync vs Meeting Polls',
    summary:
      'Full 1-on-1 & resource scheduling with live calendar sync in an 8 MB container—versus a 440 MB Next.js + Postgres meeting-poll tool.',
    seoDescription:
      'Compare VisiCal vs Rallly: live 1-on-1 booking links and Google/Outlook conflict sync in an ~8 MB SQLite container vs a ~440 MB Next.js + Postgres poll app.',
    pullSize: {
      competitorLabel: '~440 MB',
      competitorMb: 440,
      diskLabel: '~1.1 GB',
      ramLabel: '2 GB',
      ramMb: 2048,
      ramNote: 'Bundled Next.js + Postgres stack',
    },
    pricingHighlight: {
      visical: '$0 self-hosted (AGPL-3.0) · $3.50/user/mo hosted (with spreadsheets, docs, decks, drive & e-sign)',
      competitor: '$0 self-hosted (AGPL-3.0) · $10/mo Pro hosted',
    },
    keyDifferences: [
      {
        title: 'Live calendar booking vs manual group voting polls',
        body: 'Rallly is an open-source Doodle alternative for voting on group meeting times—it doesn’t replace Calendly for live 1-on-1 booking links, automatic Google/Outlook conflict checking, or two-way calendar sync. VisiCal handles live booking links, Slots email offers, and embeddable scheduling.',
      },
      {
        title: '~55× smaller Docker pull & 16× less recommended RAM',
        body: 'Rallly’s self-hosted stack pulls ~287 MB for Next.js plus PostgreSQL (~440 MB compressed, ~1.1 GB on disk) and recommends 2 GB RAM. VisiCal runs in one ~8 MB scratch container with SQLite and ~5 MB idle RAM.',
      },
      {
        title: 'Instant Slots instead of waiting on poll responses',
        body: 'When scheduling 1-on-1s, VisiCal’s Slots view lets you drag across open hours and paste clickable times right into email—the invitee clicks once and the meeting is booked and synced to both calendars immediately.',
      },
    ],
    table: [
      { feature: 'Primary job', visical: '1-on-1 & resource booking + Slots', competitor: 'Group meeting polls (Doodle-style)', winner: 'tie' },
      { feature: 'Docker pull (app + DB)', visical: '~8 MB (1 container)', competitor: '~440 MB (Next.js + Postgres)', winner: 'visical' },
      { feature: 'On-disk footprint', visical: '~20 MB', competitor: '~1.1 GB', winner: 'visical' },
      { feature: 'Recommended RAM', visical: '128 MB (~5 MB idle)', competitor: '2 GB', winner: 'visical' },
      { feature: 'Required database', visical: 'None (SQLite built in)', competitor: 'PostgreSQL required', winner: 'visical' },
      { feature: 'Google & Outlook live sync', visical: 'Two-way sync + secondary cals', competitor: 'No live booking-engine sync', winner: 'visical' },
      { feature: 'Embeddable React SDK + webhooks', visical: 'Built in (@visioffice/booking)', competitor: 'Not built in', winner: 'visical' },
      { feature: 'CLI & MCP server', visical: 'Built in (100% API parity)', competitor: 'Not built in', winner: 'visical' },
      { feature: 'Multi-participant voting polls', visical: 'Slots for 1-on-1 offers', competitor: 'Purpose-built group polls', winner: 'competitor' },
    ],
    whenChooseVisiCal: [
      'You need permanent booking links (visical.app/you/30min), live Google/Outlook conflict detection, and automatic .ics booking confirmation.',
      'You want an ultra-lightweight single-binary self-host that runs on a Raspberry Pi or $4 VPS.',
      'You want to embed booking in a product or let AI agents manage schedules over API/CLI/MCP.',
    ],
    whenChooseCompetitor: [
      'Your main problem is finding a time when 6+ people across different organizations can vote on options without connecting calendars.',
    ],
  },
];

export function getComparison(slug: string): ComparisonSpec | undefined {
  return comparisons.find((c) => c.slug === slug);
}
