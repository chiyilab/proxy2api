// 全局 message 弹窗（naive-ui 离散 API，无需 NMessageProvider 包裹）
import { createDiscreteApi } from 'naive-ui'
const { message } = createDiscreteApi(['message'])
export default message
