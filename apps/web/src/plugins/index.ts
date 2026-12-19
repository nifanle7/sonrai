// 插件入口：对外导出运行时 API。所有样式插件均为外部插件，由 runtime 的 loader 从服务端加载。
export { registerPlugin, getPlugin, allPlugins, isPluginStyle, PluginStage, validateManifest } from './runtime'
export type { RegisteredPlugin } from './runtime'
export type { PluginManifest, PluginContext, PluginController } from './types'
