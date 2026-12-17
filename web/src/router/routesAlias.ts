/**
 * 公共路由别名
 * 存放系统级公共路由路径，如布局容器、登录页等
 */
export enum RoutesAlias {
  Layout = '/index/index', // 布局容器
  Login = '/auth/login', // 登录页
  RegisterDevice = '/auth/register-device', // 设备注册页（未注册时唯一可访问页面）
  Register = '/auth/register' // 注册页（受站点配置的注册开关控制）
}
