export const VERTICALS = [
  { id: "web", label: "Web", time: true },
  { id: "images", label: "Images", time: true },
  { id: "maps", label: "Maps", time: false },
  { id: "news", label: "News", time: true },
  { id: "videos", label: "Videos", time: true },
] as const;

export type VerticalId = (typeof VERTICALS)[number]["id"];

/** Add new searchable verticals here when their provider support lands. */
export const supportsLens = (id: string) => ["web", "images"].includes(id);

export function isVerticalId(value: unknown): value is VerticalId {
  return VERTICALS.some((v) => v.id === value);
}
