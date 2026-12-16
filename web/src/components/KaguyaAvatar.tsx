import { kaguyaAvatar } from '../assets/avatars'

// 所有应用品牌与助手标识统一使用辉夜姬头像。
export function KaguyaAvatar({ className = '', alt = 'Kaguya' }: { className?: string; alt?: string }) {
  return <img {...kaguyaAvatar} className={`kaguya-avatar ${className}`} alt={alt} width={24} height={24} />
}
