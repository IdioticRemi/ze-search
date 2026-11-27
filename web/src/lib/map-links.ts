import type { PlaceInfo } from "../gen/api";
export const categoryLabel = (category = "") =>
  category.replaceAll("_", " ").replace(/^./, (c) => c.toUpperCase());

/** Zero is a real latitude/longitude; only NaN, infinite or out-of-range values are invalid. */
export const hasCoordinates = ({ lat, lon }: PlaceInfo) =>
  Number.isFinite(lat) && Number.isFinite(lon) && Math.abs(lat) <= 90 && Math.abs(lon) <= 180;

export function mapLinks(name: string, place: PlaceInfo) {
  const lat = place.lat.toFixed(7),
    lon = place.lon.toFixed(7);
  const coords = `${lat},${lon}`;
  const geo = `geo:${coords}?q=${coords}(${encodeURIComponent(name.replace(/[()]/g, ""))})`;
  return {
    device: geo,
    osm: `https://www.openstreetmap.org/?mlat=${lat}&mlon=${lon}#map=18/${lat}/${lon}`,
    google: `https://www.google.com/maps/search/?api=1&query=${encodeURIComponent(name && place.address ? `${name}, ${place.address}` : coords)}`,
    apple: `https://maps.apple.com/?ll=${coords}&q=${encodeURIComponent(name)}`,
    directions: `https://www.google.com/maps/dir/?api=1&destination=${coords}`,
  };
}
