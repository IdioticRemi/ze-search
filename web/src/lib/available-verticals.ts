import { queryOptions, useQuery } from "@tanstack/react-query";
import { getVerticals } from "./api";
import { isVerticalId, VERTICALS, type VerticalId } from "./verticals";

export type VerticalAvailability = {
  verticals: VerticalId[];
  mapAreaSearch: boolean;
};

function cached(): VerticalId[] {
  try {
    const value: unknown = JSON.parse(localStorage.getItem("ze.verticals.available") ?? "null");
    if (Array.isArray(value)) return ordered(value.filter(isVerticalId));
  } catch {
    /* Storage is optional. */
  }
  return ["web", "images"];
}

function ordered(ids: readonly VerticalId[]): VerticalId[] {
  return VERTICALS.filter((v) => v.id === "web" || ids.includes(v.id)).map((v) => v.id);
}

export const verticalsQuery = queryOptions({
  queryKey: ["verticals"],
  queryFn: async () => {
    const response = await getVerticals();
    const ids = ordered(response.verticals.filter(isVerticalId));
    try {
      localStorage.setItem("ze.verticals.available", JSON.stringify(ids));
    } catch {
      /* Optional. */
    }
    return ids;
  },
  staleTime: 30 * 60_000,
  retry: false,
});

export const verticalsInfoQuery = queryOptions({
  queryKey: ["verticals", "info"],
  queryFn: async (): Promise<VerticalAvailability> => {
    const response = await getVerticals();
    return {
      verticals: ordered(response.verticals.filter(isVerticalId)),
      mapAreaSearch: Boolean(response.mapAreaSearch),
    };
  },
  staleTime: 30 * 60_000,
  retry: false,
});

export function useAvailableVerticals() {
  return useQuery({ ...verticalsQuery, placeholderData: cached }).data ?? cached();
}

export function useMapAreaSearchSupported(enabled = true) {
  // Never assume area search is supported before the server confirms it.
  return useQuery({ ...verticalsInfoQuery, enabled }).data?.mapAreaSearch === true;
}
