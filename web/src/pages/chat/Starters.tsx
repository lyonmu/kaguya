import { BugIcon, GitDiffIcon, ListChecksIcon, PenNibIcon, SparkleIcon, TreeStructureIcon } from '@phosphor-icons/react'
import { GlassButton } from '../../components/liquid-glass/glass-button'

const projectPrompts = [
  { icon: TreeStructureIcon, name: '梳理项目结构', short: '项目结构', prompt: '梳理当前项目的目录结构，说明核心模块和调用关系。' },
  { icon: GitDiffIcon, name: '审查代码改动', short: '审查改动', prompt: '审查当前 Git 改动，指出潜在问题并提出修改建议。' },
  { icon: BugIcon, name: '排查问题', short: '排查问题', prompt: '帮我定位一个问题，先从复现条件和相关日志入手。' },
]
const chatPrompts = [
  { icon: SparkleIcon, name: '整理思路', short: '整理思路', prompt: '帮我把零散的想法整理成一份清晰的大纲。' },
  { icon: PenNibIcon, name: '润色文字', short: '润色文字', prompt: '帮我润色下面的内容，保留原意，让表达更自然。' },
  { icon: ListChecksIcon, name: '制定计划', short: '制定计划', prompt: '把我的目标拆分为可执行的步骤。' },
]

export function Starters({ project, onChoose }: { project: boolean; onChoose: (prompt: string) => void }) {
  return <div className="suggestions">
    {(project ? projectPrompts : chatPrompts).map(({ icon: Icon, name, short, prompt }) =>
      <GlassButton key={name} aria-label={name} className="starter font-medium!" tint={0.68} icon={<Icon />} iconPosition="start"
        onClick={() => onChoose(prompt)}>
        <span className="wideLabel">{name}</span><span className="shortLabel">{short}</span>
      </GlassButton>)}
  </div>
}
