import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { searchQuery } from "./queries";
/** Reserve before either lookup returns; a timeout releases layout, not the cache request. */
export function useWebPlaces(q: string, enabled: boolean, reserve: boolean, webRendered: boolean) {
  const query = useQuery({ ...searchQuery({ q, type: "maps" }), enabled });
  const [timeout, setTimeoutState] = useState({ q, reserve, expired: false });
  if (timeout.q !== q || timeout.reserve !== reserve)
    setTimeoutState({ q, reserve, expired: false });
  const expired = timeout.q === q && timeout.reserve === reserve && timeout.expired;
  useEffect(() => {
    if (!webRendered || !reserve || query.isFetched || expired) return;
    const timer = setTimeout(() => setTimeoutState({ q, reserve, expired: true }), 2500);
    return () => clearTimeout(timer);
  }, [q, reserve, webRendered, query.isFetched, expired]);
  const places = query.data?.results.filter((r) => r.kind === "place" && r.place).slice(0, 3) ?? [];
  return {
    places,
    hint: query.data?.hint,
    visible:
      reserve &&
      !expired &&
      !query.isError &&
      (!query.isFetched || places.length > 0 || query.data?.hint === "home_area_required"),
    pending: !query.data,
  };
}
