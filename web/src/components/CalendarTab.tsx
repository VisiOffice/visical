import "@visioffice/calendar/workspace.css";
import { CalendarWorkspace } from "@visioffice/calendar/workspace";
import type { Account, ConnectionItem, EventType } from "../api";

interface CalendarTabProps {
  account: Account;
  connections: ConnectionItem[];
  eventTypes: EventType[];
  sidebarCollapsed?: boolean;
  onSetSidebarCollapsed?: (collapsed: boolean) => void;
  onSwitchTab: (tab: string) => void;
  onRefreshWorkspace: () => Promise<void>;
  onError: (msg: string | null) => void;
}

export function CalendarTab(props: CalendarTabProps) {
  return <CalendarWorkspace {...props} />;
}
