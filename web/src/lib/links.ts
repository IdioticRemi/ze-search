/** Outbound result links never send a Referer; optionally open in a new tab. */
export const linkProps = (newTab: boolean): { target?: string; rel: string } =>
  newTab ? { target: "_blank", rel: "noopener noreferrer" } : { rel: "noreferrer" };
