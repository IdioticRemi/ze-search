export const MODAL_OVERLAY_SELECTOR = 'dialog[open], [role="dialog"][aria-modal="true"]';
export const NESTED_POPUP_SELECTOR = 'dialog[open], [role="menu"], [data-popup-open]';
export const ANY_OVERLAY_SELECTOR = `${MODAL_OVERLAY_SELECTOR}, [role="menu"], [data-popup-open]`;

export function hasOpenModal() {
  return Boolean(document.querySelector(MODAL_OVERLAY_SELECTOR));
}

export function hasNestedPopup() {
  return Boolean(document.querySelector(NESTED_POPUP_SELECTOR));
}

export function hasOpenOverlay() {
  return Boolean(document.querySelector(ANY_OVERLAY_SELECTOR));
}
