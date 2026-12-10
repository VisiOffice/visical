# @visioffice/calendar

Embeddable React calendar components for [VisiCal](https://visical.app) and the Visi Office suite, licensed under **Apache-2.0**.

## Entry points

- **`@visioffice/calendar`** (~5 kB gzipped): lightweight inbox/mail components (`<InviteCard />`, `<AgendaDrawer />`, `<SlotsPicker />`) + `@visioffice/calendar/styles.css`.
- **`@visioffice/calendar/workspace`**: full keyboard-first `<CalendarWorkspace />` (live NLP inspector, Local Time, Slots drag overlay, Main Calendars, Event Templates, and shared shortcut map) + `@visioffice/calendar/workspace.css`. Designed to be lazy-loaded via `React.lazy()` so host apps like Visi Mail never pay its bundle cost until the calendar opens.

```tsx
import { AgendaDrawer, InviteCard, SlotsPicker } from "@visioffice/calendar";
import "@visioffice/calendar/styles.css";

// Lazy-load the full calendar workspace only when opened:
const CalendarWorkspace = React.lazy(() =>
  import("@visioffice/calendar/workspace").then((m) => ({ default: m.CalendarWorkspace })),
);
```

## License

Apache-2.0. See [LICENSE](./LICENSE).
