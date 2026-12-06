import { queryOptions } from "@tanstack/react-query";

import { apiRequest } from "../../lib/api/client";
import {
  type Installation,
  type Repository,
  installationsQueryOptions,
  repositoriesQueryOptions,
} from "../monitor/api";

export interface Page<T> {
  items: T[];
  page: number;
  per_page: number;
  total: number;
}

export type { Installation, Repository };
export { installationsQueryOptions, repositoriesQueryOptions };

export interface WebhookDeliveryItem {
  id: string;
  delivery_id: string;
  event_type: string;
  action?: string;
  repository_full_name?: string;
  status: string;
  error_code?: string;
  last_error_code?: string;
  attempt_count?: number;
  received_at: string;
  processed_at?: string;
}

export interface WebhookDeliveryDetail {
  delivery: WebhookDeliveryItem;
  payload_json?: Record<string, unknown> | unknown[] | null;
  payload_raw?: string;
}

export function webhookDeliveriesQueryOptions(params: {
  page?: number;
  per_page?: number;
  status?: string;
  event_type?: string;
  repository?: string;
}) {
  const sp = new URLSearchParams();
  if (params.page) sp.set("page", String(params.page));
  if (params.per_page) sp.set("per_page", String(params.per_page));
  if (params.status) sp.set("status", params.status);
  if (params.event_type) sp.set("event_type", params.event_type);
  if (params.repository) sp.set("repository", params.repository);
  const q = sp.toString() ? `?${sp.toString()}` : "";

  return queryOptions({
    queryKey: ["webhook-deliveries", params] as const,
    queryFn: () => apiRequest<Page<WebhookDeliveryItem>>(`/api/v1/webhook-deliveries${q}`),
    staleTime: 10_000,
  });
}

export function webhookDeliveryDetailQueryOptions(id: string) {
  return queryOptions({
    queryKey: ["webhook-delivery-detail", id] as const,
    queryFn: () => apiRequest<WebhookDeliveryDetail>(`/api/v1/webhook-deliveries/${encodeURIComponent(id)}`),
    enabled: Boolean(id),
    staleTime: 60_000,
  });
}

export async function replayWebhookDelivery(
  id: string,
): Promise<{ status?: string; id?: string; delivery_id: string }> {
  return apiRequest<{ status?: string; id?: string; delivery_id: string }>(
    `/api/v1/webhook-deliveries/${encodeURIComponent(id)}/replay`,
    { method: "POST" },
  );
}
