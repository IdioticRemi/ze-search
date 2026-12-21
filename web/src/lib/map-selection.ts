import { createContext } from "react";
import type { Result } from "../gen/api";

export const MapSelection = createContext<{
  pins: Result[];
  selectedId: string | null;
  detailsId: string | null;
  show: (id: string) => void;
  openDetails: (id: string, origin?: HTMLElement | null) => void;
} | null>(null);
