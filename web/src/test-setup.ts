// jsdom implements no scrolling and logs "Not implemented" on every call,
// which buries real failures in the test output.
if (typeof window !== "undefined") {
  window.scrollTo = () => {};
}
