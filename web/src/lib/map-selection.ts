import { createContext } from "react";
import type { Result } from "../gen/api";

export const MapSelection = createContext<{
  pins: Result[];
  selectedId: string | null;
  show: (id: string) => void;
} | null>(null);
