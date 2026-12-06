import { queryOptions } from "@tanstack/react-query";

import { apiRequest } from "../../lib/api/client";
import {
  type ChannelType,
  type NotificationChannelRow,
  type OutboxItem,
  type Page,
  type SystemSettings,
  type TestScenario,
  channelsQueryOptions,
  deleteChannel,
  jevConfigQueryOptions,
  outboxQueryOptions,
  retryAllDeadOutbox,
  retryOutbox,
  saveSystemSettings,
  settingsQueryOptions,
  testChannel,
  toggleChannel,
  upsertChannel,
} from "../monitor/api";

export type {
  ChannelType,
  NotificationChannelRow,
  OutboxItem,
  Page,
  SystemSettings,
  TestScenario,
};

export {
  channelsQueryOptions,
  deleteChannel,
  jevConfigQueryOptions,
  outboxQueryOptions,
  retryAllDeadOutbox,
  retryOutbox,
  saveSystemSettings,
  settingsQueryOptions,
  testChannel,
  toggleChannel,
  upsertChannel,
};

const OUTBOX_ACTIVE_STATUSES = new Set(["pending", "sending"]);
const OUTBOX_ACTIVE_REFETCH_MS = 15_000;
const OUTBOX_IDLE_REFETCH_MS = 60_000;

export interface OutboxPagedQueryParams {
  status?: string;
  channelType?: string;
  page?: number;
  perPage?: number;
}

/** Outbox 分页查询：支持 page / per_page / status / channel_type。 */
export function outboxPagedQueryOptions(params: OutboxPagedQueryParams = {}) {
  const status = params.status ?? "";
  const channelType = params.channelType ?? "";
  const page = Math.max(1, params.page ?? 1);
  const perPage = params.perPage ?? 20;

  return queryOptions({
    queryKey: ["outbox", "paged", status, channelType, page, perPage] as const,
    queryFn: ({ signal }) => {
      const qs = new URLSearchParams({
        page: String(page),
        per_page: String(perPage),
      });
      if (status) qs.set("status", status);
      if (channelType) qs.set("channel_type", channelType);
      return apiRequest<Page<OutboxItem>>(`/api/v1/notifications/outbox?${qs.toString()}`, {
        signal,
      });
    },
    staleTime: 15_000,
    refetchInterval: (query) => {
      const items = query.state.data?.items;
      if (!items?.length) return OUTBOX_IDLE_REFETCH_MS;
      return items.some((it) => OUTBOX_ACTIVE_STATUSES.has(it.status))
        ? OUTBOX_ACTIVE_REFETCH_MS
        : OUTBOX_IDLE_REFETCH_MS;
    },
  });
}

export function outboxDeadTotalQueryOptions(channelType = "", enabled = true) {
  return queryOptions({
    queryKey: ["outbox", "dead-total", channelType] as const,
    queryFn: async ({ signal }): Promise<number> => {
      const qs = new URLSearchParams({ status: "dead", per_page: "1" });
      if (channelType) qs.set("channel_type", channelType);
      const data = await apiRequest<Page<OutboxItem>>(`/api/v1/notifications/outbox?${qs.toString()}`, {
        signal,
      });
      return data.total;
    },
    staleTime: 30_000,
    enabled,
  });
}
