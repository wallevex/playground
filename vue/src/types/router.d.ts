import 'vue-router'

// 扩展 Vue Router 的路由元信息类型，给 meta 字段提供类型检查和补全。
declare module 'vue-router' {
  interface RouteMeta {
    requiresAuth?: boolean
    guestOnly?: boolean
  }
}
