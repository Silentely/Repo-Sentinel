import { fireEvent, render, screen } from "@testing-library/react";
import { GitFork } from "lucide-react";
import { describe, expect, it, vi } from "vitest";

import {
  AccountSelector,
  BatchActionBar,
  ConfigurationDrawer,
  DataTable,
  EnableDisableButton,
  ErrorDetail,
  ExecutionProgress,
  ExecutionTimeline,
  ExpandableTableRow,
  FilterToolbar,
  MetricCard,
  MetricFilterLink,
  MetricGrid,
  ModulePageHeader,
  ModuleStatusIndicator,
  ModuleTabs,
  OverviewPanel,
  Pagination,
  PermissionNotice,
  RepositorySelector,
  ResourceCard,
  ResourceCardGrid,
  RunHistoryTable,
  SegmentedActions,
  SemanticStatus,
  SettingsSection,
  ViewModeSwitch,
} from "./index";

describe("module design system components", () => {
  it("renders ModulePageHeader, ModuleTabs, and ModuleStatusIndicator", () => {
    const onChange = vi.fn();
    render(
      <>
        <ModulePageHeader
          icon={<GitFork size={20} />}
          eyebrow="MODULE · DEMO"
          title="测试模块"
          description="模块描述"
          actions={<button type="button">主操作</button>}
        />
        <ModuleTabs
          ariaLabel="模块标签"
          activeKey="overview"
          onChange={onChange}
          items={[
            { key: "overview", label: "总览" },
            { key: "list", label: "列表" },
          ]}
          trailing={<ModuleStatusIndicator active label="自动任务已开启" />}
        />
      </>,
    );

    expect(screen.getByRole("heading", { name: "测试模块" })).toBeInTheDocument();
    expect(screen.getByText("MODULE · DEMO")).toBeInTheDocument();
    expect(screen.getByText("自动任务已开启")).toHaveAttribute("data-active", "true");
    fireEvent.click(screen.getByRole("button", { name: "列表" }));
    expect(onChange).toHaveBeenCalledWith("list");
  });

  it("supports MetricGrid, MetricCard, MetricFilterLink keyboard activation, and OverviewPanel", () => {
    const onFilter = vi.fn();
    render(
      <OverviewPanel title="运行概览" subtitle="近 7 次">
        <MetricGrid>
          <MetricCard label="成功率" value="98%" rail="accent" caption="最近批次" />
          <MetricFilterLink label="失败" value={2} rail="danger" onClick={onFilter} />
        </MetricGrid>
      </OverviewPanel>,
    );

    const clickable = screen.getByRole("button", { name: /失败/ });
    fireEvent.click(clickable);
    fireEvent.keyDown(clickable, { key: "Enter" });
    fireEvent.keyDown(clickable, { key: " " });
    expect(onFilter).toHaveBeenCalledTimes(3);
  });

  it("renders FilterToolbar, selectors, ViewModeSwitch, and BatchActionBar", () => {
    const onAccount = vi.fn();
    const onRepo = vi.fn();
    const onView = vi.fn();
    render(
      <>
        <FilterToolbar>
          <AccountSelector
            value=""
            onChange={onAccount}
            options={[{ value: "1", label: "octocat · 个人" }]}
          />
          <RepositorySelector
            value=""
            onChange={onRepo}
            options={[{ value: "octocat/hello", label: "octocat/hello" }]}
          />
          <ViewModeSwitch value="list" onChange={onView} />
        </FilterToolbar>
        <BatchActionBar countLabel="已选 2 项">
          <button type="button">批量操作</button>
        </BatchActionBar>
      </>,
    );

    fireEvent.change(screen.getByLabelText("所属账户"), { target: { value: "1" } });
    fireEvent.change(screen.getByLabelText("选择仓库"), { target: { value: "octocat/hello" } });
    fireEvent.click(screen.getByRole("button", { name: "卡片" }));

    expect(onAccount).toHaveBeenCalledWith("1");
    expect(onRepo).toHaveBeenCalledWith("octocat/hello");
    expect(onView).toHaveBeenCalledWith("cards");
    expect(screen.getByText("已选 2 项")).toBeInTheDocument();
  });

  it("renders DataTable, ExpandableTableRow, ResourceCardGrid, SegmentedActions, and EnableDisableButton", () => {
    const onSeg = vi.fn();
    const onToggle = vi.fn();
    render(
      <>
        <DataTable ariaLabel="资源表" head={<tr><th>名称</th><th>操作</th></tr>}>
          <tr>
            <td>demo/repo</td>
            <td>
              <SegmentedActions
                items={[
                  { key: "check", label: "检查", onClick: onSeg },
                  { key: "sync", label: "同步", accent: true, onClick: onSeg },
                ]}
              />
            </td>
          </tr>
          <ExpandableTableRow colSpan={2}>展开详情</ExpandableTableRow>
        </DataTable>
        <ResourceCardGrid ariaLabel="资源卡片">
          <ResourceCard
            header={<strong>demo/repo</strong>}
            badges={<SemanticStatus value="synced" />}
            footerLeft={<span>刚刚</span>}
            footerActions={<EnableDisableButton variant="icon" disabledState={false} onToggle={onToggle} />}
          />
        </ResourceCardGrid>
      </>,
    );

    fireEvent.click(screen.getByRole("button", { name: "同步" }));
    fireEvent.click(screen.getByRole("button", { name: "停用" }));
    expect(onSeg).toHaveBeenCalledTimes(1);
    expect(onToggle).toHaveBeenCalledTimes(1);
    expect(screen.getByText("展开详情")).toBeInTheDocument();
    expect(screen.getByText("已同步")).toHaveAttribute("data-tone", "success");
  });

  it("renders ConfigurationDrawer, ExecutionProgress, RunHistoryTable, ExecutionTimeline, ErrorDetail, PermissionNotice, SettingsSection, and Pagination", () => {
    const onClose = vi.fn();
    const onPage = vi.fn();
    render(
      <>
        <ExecutionProgress title="当前任务" processed={3} total={10} />
        <PermissionNotice tone="warning">权限提示</PermissionNotice>
        <ErrorDetail inline message="同步失败" errorCode="E_SYNC" />
        <RunHistoryTable columns={["操作", "状态"]}>
          <tr>
            <td>同步</td>
            <td><SemanticStatus value="failed" /></td>
          </tr>
        </RunHistoryTable>
        <ExecutionTimeline>
          <li>步骤 1</li>
        </ExecutionTimeline>
        <SettingsSection legend="基础设置">
          <p>内容</p>
        </SettingsSection>
        <Pagination page={1} total={40} size={20} setPage={onPage} />
        <ConfigurationDrawer open ariaLabel="配置抽屉" title="编辑配置" onClose={onClose}>
          <p>表单内容</p>
        </ConfigurationDrawer>
      </>,
    );

    expect(screen.getByText("3 / 10")).toBeInTheDocument();
    expect(screen.getByText("权限提示")).toBeInTheDocument();
    expect(screen.getByText("E_SYNC")).toBeInTheDocument();
    expect(screen.getByRole("dialog", { name: "配置抽屉" })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "下一页" }));
    expect(onPage).toHaveBeenCalledWith(2);

    fireEvent.click(screen.getByRole("button", { name: "关闭面板" }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("ConfigurationDrawer 支持 size、吸底 footer、navigation 切换与 dirty 未保存拦截", () => {
    const onClose = vi.fn();
    const onPrev = vi.fn();
    const onNext = vi.fn();

    render(
      <ConfigurationDrawer
        open
        size="lg"
        dirty
        ariaLabel="高级抽屉"
        title="策略详情"
        onClose={onClose}
        navigation={{
          hasPrev: true,
          hasNext: true,
          onPrev,
          onNext,
          positionLabel: "2 / 5",
        }}
        footer={<button type="button">保存配置</button>}
      >
        <p>正文</p>
      </ConfigurationDrawer>,
    );

    const drawer = screen.getByRole("dialog", { name: "高级抽屉" });
    expect(drawer).toHaveClass("rs-drawer--lg");
    expect(screen.getByText("2 / 5")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "保存配置" })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "上一条" }));
    fireEvent.click(screen.getByRole("button", { name: "下一条" }));
    expect(onPrev).toHaveBeenCalledTimes(1);
    expect(onNext).toHaveBeenCalledTimes(1);

    // dirty 为 true 时按关闭触发确认弹层
    fireEvent.click(screen.getByRole("button", { name: "关闭面板" }));
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole("dialog", { name: "放弃未保存的修改？" })).toBeInTheDocument();

    // 确认放弃才真正关闭
    fireEvent.click(screen.getByRole("button", { name: "放弃修改" }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});
