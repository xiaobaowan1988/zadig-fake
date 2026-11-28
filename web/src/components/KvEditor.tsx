import { Button, Input, Space } from "antd";
import { DeleteOutlined, PlusOutlined } from "@ant-design/icons";
import type { Kv } from "../api/types";

/** 键值对编辑器：全局变量、服务变量共用 */
export default function KvEditor({ value, onChange, readOnlyKeys = false }: { value: Kv[]; onChange: (v: Kv[]) => void; readOnlyKeys?: boolean }) {
  const set = (i: number, patch: Partial<Kv>) => onChange(value.map((kv, j) => (j === i ? { ...kv, ...patch } : kv)));
  return (
    <Space direction="vertical" style={{ width: "100%" }}>
      {value.length === 0 && <span style={{ color: "#909399" }}>暂无变量</span>}
      {value.map((kv, i) => (
        <Space.Compact key={i} style={{ width: "100%" }}>
          <Input style={{ width: "38%" }} placeholder="Key" value={kv.key} readOnly={readOnlyKeys} onChange={(e) => set(i, { key: e.target.value })} />
          <Input placeholder="Value" value={String(kv.value ?? "")} onChange={(e) => set(i, { value: e.target.value })} />
          {!readOnlyKeys && <Button icon={<DeleteOutlined />} onClick={() => onChange(value.filter((_, j) => j !== i))} />}
        </Space.Compact>
      ))}
      {!readOnlyKeys && <Button type="dashed" icon={<PlusOutlined />} onClick={() => onChange([...value, { key: "", value: "", type: "string" }])}>添加变量</Button>}
    </Space>
  );
}
