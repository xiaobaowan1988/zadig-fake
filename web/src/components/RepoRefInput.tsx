import { Input, Select, Space } from "antd";
import type { RefMode, RepoRefState } from "../lib/repoRef";

const MODES: { value: RefMode; label: string }[] = [
  { value: "branch", label: "分支" }, { value: "tag", label: "Tag" }, { value: "commit", label: "Commit" }, { value: "pr", label: "PR" },
];

/** 分支 / Tag / Commit / PR 四种模式互斥，切换模式即切换输入框 */
export default function RepoRefInput({ value, onChange }: { value?: RepoRefState; onChange?: (v: RepoRefState) => void }) {
  if (!value) return null;
  const set = (patch: Partial<RepoRefState>) => onChange?.({ ...value, ...patch });
  return (
    <Space.Compact style={{ width: "100%" }}>
      <Select style={{ width: 100 }} value={value.mode} options={MODES} onChange={(mode) => set({ mode })} />
      {value.mode === "branch" && <Input placeholder="分支名" value={value.branch} onChange={(e) => set({ branch: e.target.value })} />}
      {value.mode === "tag" && <Input placeholder="Tag 名" value={value.tag} onChange={(e) => set({ tag: e.target.value })} />}
      {value.mode === "commit" && <Input placeholder="Commit ID" value={value.commit} onChange={(e) => set({ commit: e.target.value })} />}
      {value.mode === "pr" && (
        <>
          <Input placeholder="目标分支" value={value.branch} onChange={(e) => set({ branch: e.target.value })} />
          <Input placeholder="PR 编号，逗号分隔" value={value.prs} onChange={(e) => set({ prs: e.target.value })} />
        </>
      )}
    </Space.Compact>
  );
}
