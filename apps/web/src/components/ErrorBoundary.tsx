import { Component, type ErrorInfo, type ReactNode } from 'react'
import Icon from './Icon'

// 全局错误边界：任何视图渲染崩溃都显示可恢复的错误页，而不是白屏/黑屏。
// NAS 部署无法开控制台，这个兜底尤其重要。
interface Props { children: ReactNode }
interface State { error: Error | null }

export default class ErrorBoundary extends Component<Props, State> {
  state: State = { error: null }

  static getDerivedStateFromError(error: Error): State {
    return { error }
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error('Sonrai 渲染错误:', error, info.componentStack)
  }

  private reset = () => {
    this.setState({ error: null })
    // 回到首页并刷新：清掉可能导致崩溃的局部路由状态
    location.hash = '#/home'
    location.reload()
  }

  render() {
    if (!this.state.error) return this.props.children
    return (
      <div className="crash-screen" role="alert">
        <div className="crash-card">
          <div className="crash-icon"><Icon name="warning" size={44} /></div>
          <h2>页面遇到问题</h2>
          <p className="page-sub">这通常是某个视图的数据异常导致的，刷新即可恢复。</p>
          <pre className="crash-detail">{this.state.error.message}</pre>
          <div style={{ display: 'flex', gap: 8, justifyContent: 'center', marginTop: 16 }}>
            <button className="btn primary" onClick={this.reset}>刷新回首页</button>
            <button className="btn ghost" onClick={() => this.setState({ error: null })}>继续停留</button>
          </div>
        </div>
      </div>
    )
  }
}
