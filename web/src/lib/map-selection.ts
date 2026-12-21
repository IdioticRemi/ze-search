import { createContext } from "react";
import type { Result } from "../gen/api";

export const MapSelection = createContext<{
  pins: Result[];
  selectedId: string | null;
  show: (id: string) => void;
  /** Details panel; views without one (the saved library) leave these out. */
  detailsId?: string | null;
  openDetails?: (id: string, origin?: HTMLElement | null) => void;
} | null>(null);
