package store

import (
	"context"
	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/notificationchannel"
	"time"
)

type channelStore struct {
	client *entclient.Client
	// listCache 与 storeImpl 共享（见 storeImpl.channelsCache）；测试直构时可为 nil。
	listCache        *ttlValueCache[[]NotificationChannel]
	onListInvalidate func()
}

func (s *channelStore) invalidateList() {
	if s.onListInvalidate != nil {
		s.onListInvalidate()
		return
	}
	s.listCache.Invalidate()
}

// Upsert 原样落库渠道配置：日/周/月报告子开关不做隐式回填。
// 由写入方显式给出取值（HTTP 处理层为新渠道补默认值、环境种子渠道显式开启），
// 否则「父开关开启 + 三个子开关全部关闭」这类合法状态会被静默改写。
func (s *channelStore) Upsert(ctx context.Context, in NotificationChannel) (NotificationChannel, error) {
	now := time.Now().UTC()
	if in.ID != "" {
		if _, err := s.client.NotificationChannel.Get(ctx, in.ID); err == nil {
			entity, err := s.client.NotificationChannel.UpdateOneID(in.ID).
				SetName(in.Name).
				SetEnabled(in.Enabled).
				SetTarget(in.Target).
				SetSecretEnvelope(in.SecretEnvelope).
				SetAllowPrivate(in.AllowPrivate).
				SetEventKinds(in.EventKinds).
				SetIncidentTags(in.IncidentTags).
				SetDigestEnabled(in.DigestEnabled).
				SetReceiveDailyDigest(in.ReceiveDailyDigest).
				SetReceiveWeeklyReport(in.ReceiveWeeklyReport).
				SetReceiveMonthlyReport(in.ReceiveMonthlyReport).
				SetQuietHoursEnabled(in.QuietHoursEnabled).
				SetQuietHoursStart(in.QuietHoursStart).
				SetQuietHoursEnd(in.QuietHoursEnd).
				SetQuietHoursTz(in.QuietHoursTZ).
				SetIgnoreBots(in.IgnoreBots).
				SetRepoPattern(in.RepoPattern).
				SetBranchFilter(in.BranchFilter).
				SetMinSeverity(in.MinSeverity).
				SetUpdatedAt(now).
				Save(ctx)
			if err != nil {
				return NotificationChannel{}, mapStoreError(err)
			}
			s.invalidateList()
			return channelFromEntity(entity), nil
		}
	}
	if in.ID == "" {
		in.ID = newID()
	}
	entity, err := s.client.NotificationChannel.Create().
		SetID(in.ID).
		SetChannelType(in.ChannelType).
		SetName(in.Name).
		SetEnabled(in.Enabled).
		SetTarget(in.Target).
		SetSecretEnvelope(in.SecretEnvelope).
		SetAllowPrivate(in.AllowPrivate).
		SetEventKinds(in.EventKinds).
		SetIncidentTags(in.IncidentTags).
		SetDigestEnabled(in.DigestEnabled).
		SetReceiveDailyDigest(in.ReceiveDailyDigest).
		SetReceiveWeeklyReport(in.ReceiveWeeklyReport).
		SetReceiveMonthlyReport(in.ReceiveMonthlyReport).
		SetQuietHoursEnabled(in.QuietHoursEnabled).
		SetQuietHoursStart(in.QuietHoursStart).
		SetQuietHoursEnd(in.QuietHoursEnd).
		SetQuietHoursTz(in.QuietHoursTZ).
		SetIgnoreBots(in.IgnoreBots).
		SetRepoPattern(in.RepoPattern).
		SetBranchFilter(in.BranchFilter).
		SetMinSeverity(in.MinSeverity).
		SetCreatedAt(now).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		return NotificationChannel{}, mapStoreError(err)
	}
	s.invalidateList()
	return channelFromEntity(entity), nil
}

func (s *channelStore) Get(ctx context.Context, id string) (NotificationChannel, error) {
	entity, err := s.client.NotificationChannel.Get(ctx, id)
	if err != nil {
		return NotificationChannel{}, mapStoreError(err)
	}
	return channelFromEntity(entity), nil
}

func (s *channelStore) GetEnabledByType(ctx context.Context, channelType string) (NotificationChannel, error) {
	entity, err := s.client.NotificationChannel.Query().
		Where(notificationchannel.ChannelTypeEQ(channelType), notificationchannel.EnabledEQ(true)).
		Order(entclient.Desc(notificationchannel.FieldUpdatedAt)).
		First(ctx)
	if err != nil {
		return NotificationChannel{}, mapStoreError(err)
	}
	return channelFromEntity(entity), nil
}

func (s *channelStore) GetByType(ctx context.Context, channelType string) (NotificationChannel, error) {
	entity, err := s.client.NotificationChannel.Query().
		Where(notificationchannel.ChannelTypeEQ(channelType)).
		Order(entclient.Desc(notificationchannel.FieldEnabled), entclient.Desc(notificationchannel.FieldUpdatedAt)).
		First(ctx)
	if err != nil {
		return NotificationChannel{}, mapStoreError(err)
	}
	return channelFromEntity(entity), nil
}

func cloneChannels(in []NotificationChannel) []NotificationChannel {
	if in == nil {
		return nil
	}
	out := make([]NotificationChannel, len(in))
	for i, ch := range in {
		out[i] = ch
		if ch.EventKinds != nil {
			out[i].EventKinds = append([]string(nil), ch.EventKinds...)
		}
		if ch.IncidentTags != nil {
			out[i].IncidentTags = append([]string(nil), ch.IncidentTags...)
		}
	}
	return out
}

func (s *channelStore) List(ctx context.Context) ([]NotificationChannel, error) {
	if cached, ok := s.listCache.Get(); ok {
		return cloneChannels(cached), nil
	}
	rows, err := s.client.NotificationChannel.Query().All(ctx)
	if err != nil {
		return nil, mapStoreError(err)
	}
	out := make([]NotificationChannel, 0, len(rows))
	for _, row := range rows {
		out = append(out, channelFromEntity(row))
	}
	s.listCache.Set(cloneChannels(out))
	return out, nil
}

func (s *channelStore) DisableOthersOfType(ctx context.Context, channelType, keepID string) error {
	_, err := s.client.NotificationChannel.Update().
		Where(
			notificationchannel.ChannelTypeEQ(channelType),
			notificationchannel.IDNEQ(keepID),
			notificationchannel.EnabledEQ(true),
		).
		SetEnabled(false).
		SetUpdatedAt(time.Now().UTC()).
		Save(ctx)
	if err == nil {
		s.invalidateList()
	}
	return mapStoreError(err)
}

func (s *channelStore) Delete(ctx context.Context, id string) error {
	err := s.client.NotificationChannel.DeleteOneID(id).Exec(ctx)
	if err == nil {
		s.invalidateList()
	}
	return mapStoreError(err)
}

func (s *channelStore) ToggleEnabled(ctx context.Context, id string, enabled bool) error {
	_, err := s.client.NotificationChannel.UpdateOneID(id).
		SetEnabled(enabled).
		SetUpdatedAt(time.Now().UTC()).
		Save(ctx)
	if err == nil {
		s.invalidateList()
	}
	return mapStoreError(err)
}

func (s *channelStore) SetQuietHoursEnabled(ctx context.Context, id string, enabled bool) error {
	_, err := s.client.NotificationChannel.UpdateOneID(id).
		SetQuietHoursEnabled(enabled).
		SetUpdatedAt(time.Now().UTC()).
		Save(ctx)
	if err == nil {
		s.invalidateList()
	}
	return mapStoreError(err)
}

func channelFromEntity(e *entclient.NotificationChannel) NotificationChannel {
	return NotificationChannel{
		ID: e.ID, ChannelType: e.ChannelType, Name: e.Name, Enabled: e.Enabled,
		Target: e.Target, SecretEnvelope: e.SecretEnvelope, AllowPrivate: e.AllowPrivate,
		EventKinds: e.EventKinds, IncidentTags: e.IncidentTags, DigestEnabled: e.DigestEnabled,
		ReceiveDailyDigest: e.ReceiveDailyDigest, ReceiveWeeklyReport: e.ReceiveWeeklyReport, ReceiveMonthlyReport: e.ReceiveMonthlyReport,
		QuietHoursEnabled: e.QuietHoursEnabled, QuietHoursStart: e.QuietHoursStart, QuietHoursEnd: e.QuietHoursEnd, QuietHoursTZ: e.QuietHoursTz,
		IgnoreBots:  e.IgnoreBots,
		RepoPattern: e.RepoPattern, BranchFilter: e.BranchFilter, MinSeverity: e.MinSeverity,
		CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
	}
}
