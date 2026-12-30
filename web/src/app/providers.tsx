import { QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { MotionConfig } from "motion/react";

import { ToastViewport } from "../components/toast";
import { TRANSITIONS } from "../lib/motion";
import { queryClient } from "../lib/query-client";
import { router } from "./router";

export function AppProviders() {
  return (
    <MotionConfig reducedMotion="user" transition={TRANSITIONS.enter}>
      <QueryClientProvider client={queryClient}>
        <RouterProvider router={router} context={{ queryClient }} />
        <ToastViewport />
      </QueryClientProvider>
    </MotionConfig>
  );
}
