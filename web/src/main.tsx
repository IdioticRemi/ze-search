import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "./index.css";
import { aiConfigQuery } from "./lib/ai";
import { prefsQuery } from "./lib/queries";
import { router } from "./router";

const queryClient = new QueryClient({
  defaultOptions: {
    queries: { refetchOnWindowFocus: false },
  },
});
// Start loading preferences immediately; UI uses defaults until they arrive.
void queryClient.prefetchQuery(prefsQuery);
void queryClient.prefetchQuery(aiConfigQuery);
// Finished AI answers stay replayable for back/forward for 30 minutes.
queryClient.setQueryDefaults(["ai", "answer"], { gcTime: 30 * 60_000 });

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  </StrictMode>,
);
