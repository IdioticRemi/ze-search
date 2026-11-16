export function formatDistance(metres: number | undefined): string {
  if (metres === undefined) return "";
  if (metres < 1000) return `${Math.round(metres / 10) * 10} m`;
  if (metres < 100_000) return `${(metres / 1000).toFixed(1)} km`;
  return `${Math.round(metres / 1000)} km`;
}
