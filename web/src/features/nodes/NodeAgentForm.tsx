import { useState } from "react";
import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import type {
  Agent,
  AgentMemory,
  AgentMemoryUpdate,
  ModelInfo,
} from "@/api/types.gen";
import { AgentMemoryCard } from "@/features/agents/AgentMemoryCard";
import type { NodeDescriptor } from "@/api/hub.gen";
import { ErrorNotice } from "@/components/common";
import { Checkbox } from "@/components/ui/checkbox";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from "@/components/ui/select";
import { nodeApi } from "./nodes";

type Choice = { id: string; name: string; available?: boolean; path?: string };

function joinRemotePath(base: string, rel: string): string {
  const cleanRel = rel.trim().replace(/^[/\\]+/, "");
  if (!cleanRel) return base;
  return `${base.replace(/[/\\]+$/, "")}/${cleanRel}`;
}
export const canManage = (node: NodeDescriptor) =>
  node.online &&
  !node.draining &&
  node.accessLevel === "admin" &&
  node.features?.includes("agent_manage_v1");

function ChoiceField({
  label,
  value,
  items,
  change,
}: {
  label: string;
  value: string;
  items: Choice[];
  change: (id: string) => void;
}) {
  return (
    <label className="flex flex-col gap-1.5 text-[13px] font-medium">
      <span>{label}</span>
      <Select value={value} onValueChange={change}>
        <SelectTrigger aria-label={label} className="w-full bg-background">
          <SelectValue placeholder={`选择${label}`} />
        </SelectTrigger>
        <SelectContent>
          {items.map((x) => (
            <SelectItem key={x.id} value={x.id}>
              {x.name || x.id}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </label>
  );
}

export function NodeTargetSelect({
  nodes,
  value,
  change,
  local = false,
}: {
  nodes: NodeDescriptor[];
  value: string;
  change: (id: string) => void;
  local?: boolean;
}) {
  const items = nodes.map((node) => ({ id: node.nodeId, name: node.name }));
  if (local) items.unshift({ id: "local", name: "本机" });
  return (
    <ChoiceField
      label="运行设备"
      value={value || "local"}
      items={items}
      change={(id) => change(id === "local" ? "" : id)}
    />
  );
}

export function NodeAgentForm({
  node,
  agent,
  done,
}: {
  node: NodeDescriptor;
  agent?: Agent;
  done: (a: Agent) => void;
}) {
  const id = node.nodeId;
  const [name, setName] = useState(agent?.name ?? "");
  const [description, setDescription] = useState(
    agent?.profile.description ?? "",
  );
  const [instructions, setInstructions] = useState(
    agent?.profile.instructions ?? "",
  );
  const [memoryEnabled, setMemoryEnabled] = useState(
    agent?.profile.memoryEnabled !== false,
  );
  const [memoryIsolateExternal, setMemoryIsolateExternal] = useState(
    agent?.profile.memoryIsolateExternal !== false,
  );
  const [disableNativeMemory, setDisableNativeMemory] = useState(
    !!agent?.profile.disableNativeMemory,
  );
  const [provider, setProvider] = useState(agent?.profile.provider ?? "");
  const [model, setModel] = useState(agent?.profile.model ?? "");
  const [project, setProject] = useState(
    agent?.profile.projectId ? "project/" + agent.profile.projectId : "",
  );
  const [directory, setDirectory] = useState("");
  const qc = useQueryClient();
  const providers = useQuery({
    queryKey: ["node", id, "providers"],
    queryFn: () => nodeApi<Choice[]>(id, "/providers"),
  });
  const projects = useQuery({
    queryKey: ["node", id, "projects"],
    queryFn: () => nodeApi<Choice[]>(id, "/projects"),
  });
  const roots = useQuery({
    queryKey: ["node", id, "browse-roots"],
    queryFn: () => nodeApi<Choice[]>(id, "/fs/browse"),
  });
  const [skillIDs, setSkillIDs] = useState<string[]>();
  const skills = useQuery({
    queryKey: ["node", id, "skills", agent?.id ?? ""],
    enabled: node.features.includes("agent_skills_v1"),
    queryFn: () =>
      nodeApi<(Choice & { selected?: boolean })[]>(
        id,
        "/skills" + (agent ? "?agent=" + encodeURIComponent(agent.id) : ""),
      ),
  });
  const selectedSkills =
    skillIDs ?? skills.data?.filter((s) => s.selected).map((s) => s.id) ?? [];
  const models = useQuery({
    queryKey: ["node", id, "models", provider],
    enabled: !!provider,
    queryFn: () =>
      nodeApi<ModelInfo[]>(
        id,
        `/providers/${encodeURIComponent(provider)}/models`,
      ),
  });
  const choices = [
    ...(projects.data ?? []).map((x) => ({ ...x, id: "project/" + x.id })),
    ...(roots.data ?? []).map((x) => ({ ...x, id: "root/" + x.id })),
  ];
  const save = useMutation({
    mutationFn: async (archive: boolean) => {
      const profile: Record<string, unknown> = {
        description,
        instructions,
        provider,
        model,
        memoryEnabled,
        memoryIsolateExternal,
        disableNativeMemory,
      };
      if (skillIDs !== undefined) {
        const byId = new Map((skills.data ?? []).map((s) => [s.id, s.path ?? ""]));
        profile.skills = skillIDs.map((sid) => byId.get(sid) ?? sid);
      }
      if (project.startsWith("project/")) {
        profile.projectId = project.slice(8);
      } else if (project.startsWith("root/")) {
        const rootBase = roots.data?.find((r) => r.id === project.slice(5))?.path ?? "";
        profile.projectId = "";
        profile.roots = [
          { id: "root", path: rootBase ? joinRemotePath(rootBase, directory) : "" },
        ];
        profile.primaryRootId = "root";
      }
      const value = await nodeApi<Agent>(
        id,
        agent ? `/agents/${agent.id}` : "/agents",
        {
          name,
          updatedAt: agent?.updatedAt,
          archived: archive,
          profile,
        },
        agent ? "PATCH" : "POST",
      );
      await Promise.all([
        qc.invalidateQueries({ queryKey: ["node", id] }),
        qc.invalidateQueries({ queryKey: ["remote", "nodes"] }),
      ]);
      done(value);
    },
  });
  const error =
    save.error ||
    providers.error ||
    models.error ||
    projects.error ||
    roots.error ||
    skills.error;
  return (
    <form
      className="flex w-full flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        if (!save.isPending) save.mutate(false);
      }}
    >
      <div className="panel-surface flex flex-col gap-4 p-5">
        <label className="flex flex-col gap-1.5 text-[13px] font-medium">
          <span>名称</span>
          <Input
            value={name}
            required
            maxLength={100}
            className="bg-background"
            onChange={(e) => setName(e.target.value)}
          />
        </label>
        <div className="grid gap-4 sm:grid-cols-2">
          <ChoiceField
            label="运行时"
            value={provider}
            items={(providers.data ?? []).filter(
              (p) => p.available || p.id === provider,
            )}
            change={(p) => {
              setProvider(p);
              setModel("");
            }}
          />
          {!!models.data?.length && (
            <ChoiceField
              label="模型"
              value={model}
              items={models.data}
              change={setModel}
            />
          )}
        </div>
        <ChoiceField
          label="项目或允许目录"
          value={project}
          items={choices}
          change={setProject}
        />
        {project.startsWith("root/") && (
          <label className="flex flex-col gap-1.5 text-[13px] font-medium">
            <span>子目录</span>
            <Input
              placeholder="."
              className="bg-background"
              value={directory}
              onChange={(e) => setDirectory(e.target.value)}
            />
          </label>
        )}
        {!agent && projects.isSuccess && roots.isSuccess && !choices.length && (
          <p className="text-xs text-muted-foreground">
            请先在目标设备创建项目，或在「远程与设备」添加允许目录。
          </p>
        )}
        <label className="flex flex-col gap-1.5 text-[13px] font-medium">
          <span>简介</span>
          <Input
            className="bg-background"
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </label>
        <label className="flex flex-col gap-1.5 text-[13px] font-medium">
          <span>指令</span>
          <Textarea
            rows={4}
            className="bg-background"
            value={instructions}
            onChange={(e) => setInstructions(e.target.value)}
          />
        </label>
        <AgentMemoryCard
          agentId={agent?.id}
          nodeId={id}
          creating={!agent}
          disabled={!canManage(node)}
          readOnly={!canManage(node) || !!agent?.archived}
          memoryEnabled={memoryEnabled}
          memoryIsolateExternal={memoryIsolateExternal}
          disableNativeMemory={disableNativeMemory}
          onChange={(patch) => {
            if (patch.memoryEnabled !== undefined) {
              setMemoryEnabled(patch.memoryEnabled);
            }
            if (patch.memoryIsolateExternal !== undefined) {
              setMemoryIsolateExternal(patch.memoryIsolateExternal);
            }
            if (patch.disableNativeMemory !== undefined) {
              setDisableNativeMemory(patch.disableNativeMemory);
            }
          }}
          fetchMemory={
            agent
              ? () => nodeApi<AgentMemory>(id, `/agents/${agent.id}/memory`)
              : undefined
          }
          saveMemory={
            agent
              ? (body: AgentMemoryUpdate) =>
                  nodeApi<AgentMemory>(
                    id,
                    `/agents/${agent.id}/memory`,
                    body,
                    "PUT",
                  )
              : undefined
          }
          postMemory={
            agent
              ? (subpath: string, body: unknown) =>
                  nodeApi<AgentMemory>(
                    id,
                    `/agents/${agent.id}/memory${subpath}`,
                    body,
                    "POST",
                  )
              : undefined
          }
        />
        {!!skills.data?.length && (
          <fieldset className="flex flex-col gap-2">
            <legend className="mb-1 text-[13px] font-medium">技能</legend>
            <div className="grid gap-2 sm:grid-cols-2">
              {skills.data.map((skill) => (
                <label
                  key={skill.id}
                  className="flex cursor-pointer items-center gap-2 rounded-lg border border-(--surface-border) bg-background px-3 py-2 text-[13px]"
                >
                  <Checkbox
                    checked={selectedSkills.includes(skill.id)}
                    onCheckedChange={(checked) =>
                      setSkillIDs(
                        checked === true
                          ? [...selectedSkills, skill.id]
                          : selectedSkills.filter((sid) => sid !== skill.id),
                      )
                    }
                  />
                  <span className="truncate">{skill.name}</span>
                </label>
              ))}
            </div>
          </fieldset>
        )}
      </div>
      {error && <ErrorNotice error={error} />}
      <div className="flex items-center gap-2">
        <Button
          disabled={
            save.isPending ||
            !name.trim() ||
            !provider ||
            (!agent && !project) ||
            !canManage(node)
          }
        >
          {agent ? "保存" : "创建 Agent"}
        </Button>
        {agent && (
          <Button
            type="button"
            variant="outline"
            disabled={save.isPending || !canManage(node)}
            onClick={() => {
              if (confirm("归档此 Agent？")) save.mutate(true);
            }}
          >
            归档
          </Button>
        )}
      </div>
    </form>
  );
}
