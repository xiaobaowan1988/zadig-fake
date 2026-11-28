import { useState } from "react";
import { Link, Navigate, Route, Routes, useLocation } from "react-router-dom";
import { Input, Tooltip } from "antd";
import { CloseOutlined, AppstoreOutlined, ApartmentOutlined, CodeOutlined, ExperimentOutlined, ScanOutlined, SettingOutlined, TagsOutlined, BuildOutlined } from "@ant-design/icons";
import EnvPage from "./pages/EnvPage";
import ServiceDetail from "./pages/ServiceDetail";
import WorkflowList from "./pages/WorkflowList";
import WorkflowTasks from "./pages/WorkflowTasks";

const read = () => { try { return localStorage.getItem("projectKey") ?? "demo"; } catch { return "demo"; } };

/** 未接入的标签页：保持与 Zadig 一致的导航结构，但置灰并说明 */
const Disabled = ({ icon, label }: { icon: React.ReactNode; label: string }) => (
  <Tooltip title="本控制台暂未接入"><span className="zd-disabled">{icon}{label}</span></Tooltip>
);

export default function App() {
  const [project, setProject] = useState(read);
  const { pathname } = useLocation();
  const inWorkflow = pathname.startsWith("/workflows");
  const onProject = (v: string) => { setProject(v); try { localStorage.setItem("projectKey", v); } catch { /* ignore */ } };
  const crumbs = pathname.startsWith("/envs") ? pathname.split("/").filter(Boolean).slice(1).filter((x) => x !== "services") : pathname.split("/").filter(Boolean).slice(1);

  return (
    <div className="zd-shell">
      <aside className="zd-side">
        <CloseOutlined className="zd-logo" />
        <ApartmentOutlined /><AppstoreOutlined /><BuildOutlined /><ExperimentOutlined />
        <span style={{ flex: 1 }} /><SettingOutlined style={{ marginBottom: 16 }} />
      </aside>
      <div className="zd-main">
        <div className="zd-top">
          <span>项目</span><span className="sep">&gt;</span>
          <Input size="small" value={project} onChange={(e) => onProject(e.target.value)} style={{ width: 160 }} />
          <span className="sep">&gt;</span><span className={crumbs.length ? "" : "cur"}>{inWorkflow ? "工作流" : "环境"}</span>
          {crumbs.map((c, i) => (<span key={c} style={{ display: "contents" }}><span className="sep">&gt;</span><span className={i === crumbs.length - 1 ? "cur" : ""}>{c}</span></span>))}
        </div>
        <nav className="zd-nav">
          <Link to="/workflows" className={inWorkflow ? "active" : ""}><ApartmentOutlined />工作流</Link>
          <Link to="/envs" className={inWorkflow ? "" : "active"}><CodeOutlined />环境</Link>
          <Disabled icon={<AppstoreOutlined />} label="服务" />
          <Disabled icon={<BuildOutlined />} label="构建" />
          <Disabled icon={<ExperimentOutlined />} label="测试" />
          <Disabled icon={<ScanOutlined />} label="代码扫描" />
          <Disabled icon={<TagsOutlined />} label="版本管理" />
          <span className="spacer" id="zd-nav-extra" />
        </nav>
        <main className="zd-content">
          <Routes>
            <Route path="/" element={<Navigate to="/envs" replace />} />
            <Route path="/envs" element={<EnvPage project={project} />} />
            <Route path="/envs/:name" element={<EnvPage project={project} />} />
            <Route path="/envs/:name/services/:service" element={<ServiceDetail project={project} />} />
            <Route path="/workflows" element={<WorkflowList project={project} />} />
            <Route path="/workflows/:name" element={<WorkflowTasks project={project} />} />
          </Routes>
        </main>
      </div>
    </div>
  );
}
