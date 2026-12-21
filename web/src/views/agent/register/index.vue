<!-- 设备注册：新设备上电后唯一可访问的页面 -->
<template>
  <div class="register-page">
    <div class="register-card">
      <div class="mb-6 flex items-center gap-3">
        <div class="logo-mark">SD</div>
        <div>
          <h2 class="text-xl font-semibold">设备注册</h2>
          <p class="mt-1 text-sm text-gray-500">
            设备尚未注册，请记录设备标识并在控制面完成后入库后填写控制器信息
          </p>
        </div>
      </div>

      <ElAlert
        v-if="loadError"
        type="error"
        :closable="false"
        show-icon
        :title="loadError"
        class="mb-4"
      />

      <div class="device-id-box mb-5">
        <div class="text-xs text-gray-500">设备唯一标识（device-id）</div>
        <div class="mt-1 flex items-center gap-2">
          <span ref="deviceIdRef" class="device-id">{{ reg?.deviceId || '-' }}</span>
          <ElButton size="small" link type="primary" @click="copyDeviceId">复制</ElButton>
        </div>
        <div class="mt-2 text-xs text-gray-400">
          主机名：{{ reg?.hostname || '-' }} ・ 该标识由设备核心硬件派生，重装系统不会变化
        </div>
      </div>

      <div class="steps mb-5">
        <span v-for="(t, i) in steps" :key="t" class="step" :class="{ 'is-active': i === 0 }">
          <span class="step-index">{{ i + 1 }}</span>{{ t }}
        </span>
      </div>

      <ElForm label-position="top" @submit.prevent="submit">
        <ElFormItem label="控制器地址（含端口）">
          <ElInput
            v-model="controllerUrl"
            placeholder="http://10.0.0.10:8080"
            class="font-mono"
            clearable
          />
        </ElFormItem>
        <ElFormItem label="一次性入网令牌">
          <ElInput
            v-model="enrollToken"
            type="password"
            show-password
            placeholder="控制面「节点管理 → 入网令牌」创建"
          />
        </ElFormItem>
        <ElButton type="primary" class="w-full" :loading="submitting" @click="submit">
          提交注册
        </ElButton>
      </ElForm>

      <div class="mt-5 rounded-md bg-gray-50 p-3 text-xs leading-6 text-gray-500 dark:bg-gray-800">
        <div>1. 把设备唯一标识登记到控制面「设备库存」，并执行出库。</div>
        <div>2. 在控制面「节点管理 → 入网令牌」创建一次性令牌。</div>
        <div>3. 在此填写控制器地址与令牌提交，Agent 自动重启并申请入网。</div>
        <div>4. 控制面审批后，本机即可用管理口令登录使用全部功能。</div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
  import { ElMessage } from 'element-plus'
  import { fetchRegistration, submitRegistration, type RegistrationState } from '@/api/agent'
  import { HttpError } from '@/utils/http/error'
  import { resetDeviceRegistrationCache } from '@/router/guards/beforeEach'
  import { copyText, selectElementText } from '@/utils/clipboard'

  defineOptions({ name: 'AgentRegister' })

  const steps = ['记录设备标识', '控制面入库/出库', '填写并注册', '审批入网']
  const reg = ref<RegistrationState | null>(null)
  const loadError = ref('')
  const controllerUrl = ref('')
  const enrollToken = ref('')
  const submitting = ref(false)

  const load = async () => {
    try {
      reg.value = await fetchRegistration()
      loadError.value = ''
      if (reg.value.registered) {
        // 已注册：直接进入登录页
        window.location.hash = '#/auth/login'
      }
    } catch (e: any) {
      loadError.value = e?.message || '读取注册状态失败，请稍后重试'
    }
  }

  // 设备本地平台多为 HTTP + IP 访问（非安全上下文），使用兼容实现
  const deviceIdRef = ref<HTMLElement | null>(null)

  // 设备本地平台多为 HTTP + IP 访问（非安全上下文），先尝试兼容复制；
  // 浏览器完全禁用剪贴板时自动选中文本，提示用户按 Ctrl+C / ⌘+C。
  const copyDeviceId = async () => {
    if (!reg.value?.deviceId) return
    const ok = await copyText(reg.value.deviceId)
    if (ok) {
      ElMessage.success('设备标识已复制')
      return
    }
    selectElementText(deviceIdRef.value)
    ElMessage.warning('浏览器已禁用自动复制：设备标识已选中，请按 Ctrl+C（Mac 为 ⌘+C）复制')
  }

  const submit = async () => {
    if (!controllerUrl.value.trim()) {
      ElMessage.warning('请填写控制器地址')
      return
    }
    if (!enrollToken.value.trim()) {
      ElMessage.warning('请填写入网令牌')
      return
    }
    submitting.value = true
    try {
      const res = await submitRegistration(controllerUrl.value.trim(), enrollToken.value.trim())
      resetDeviceRegistrationCache()
      ElMessage.success(res?.message || '注册成功')
      // 注册后进入登录页，用管理口令登录使用平台
      setTimeout(() => {
        window.location.hash = '#/auth/login'
      }, 1200)
    } catch (e: any) {
      if (e instanceof HttpError) return
      ElMessage.error(e?.message || '注册失败')
    } finally {
      submitting.value = false
    }
  }

  onMounted(load)
</script>

<style scoped lang="scss">
  .register-page {
    display: flex;
    align-items: center;
    justify-content: center;
    min-height: 100vh;
    padding: 24px;
    background: linear-gradient(135deg, #eef2ff 0%, #f8fafc 45%, #ecfdf5 100%);
  }
  .register-card {
    width: 100%;
    max-width: 560px;
    padding: 28px 32px 24px;
    background: #fff;
    border-radius: 14px;
    box-shadow: 0 18px 40px rgb(15 23 42 / 10%);
  }
  .logo-mark {
    display: flex;
    align-items: center;
    justify-content: center;
    width: 44px;
    height: 44px;
    font-size: 16px;
    font-weight: 700;
    color: #fff;
    background: #2563eb;
    border-radius: 12px;
  }
  .device-id-box {
    padding: 14px 16px;
    background: #f8fafc;
    border: 1px dashed #cbd5e1;
    border-radius: 10px;
  }
  .steps {
    display: flex;
    flex-wrap: wrap;
    gap: 6px 10px;
    font-size: 12px;
    color: #6b7280;
  }
  .step {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 4px 10px;
    white-space: nowrap;
    background: #f1f5f9;
    border-radius: 999px;
  }
  .step.is-active {
    color: #1d4ed8;
    background: #e0eaff;
  }
  .step-index {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 16px;
    height: 16px;
    font-size: 10px;
    font-weight: 600;
    color: #fff;
    background: #94a3b8;
    border-radius: 50%;
  }
  .step.is-active .step-index {
    background: #2563eb;
  }
  .device-id {
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    font-size: 15px;
    font-weight: 600;
    letter-spacing: 0.4px;
    word-break: break-all;
  }
</style>