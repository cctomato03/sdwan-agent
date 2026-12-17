<!-- 关于：版本信息、修改 PIN、安全说明 -->
<template>
  <div class="art-full-height">
    <div class="mb-3">
      <h3 class="text-lg font-semibold">关于</h3>
      <p class="mt-1 text-sm text-gray-500">版本信息与本地设备安全设置</p>
    </div>

    <ElRow :gutter="16">
      <ElCol :xs="24" :lg="12">
        <ElCard shadow="never" class="mb-4">
          <template #header><span class="font-medium">版本信息</span></template>
          <ElDescriptions :column="1" border>
            <ElDescriptionsItem label="Agent 版本">
              <span class="font-mono text-xs">{{ ver?.agentVersion || '-' }}</span>
            </ElDescriptionsItem>
            <ElDescriptionsItem label="Nebula 版本">
              <span class="font-mono text-xs">{{ ver?.nebulaVersion || '-' }}</span>
            </ElDescriptionsItem>
            <ElDescriptionsItem label="协议版本">{{
              ver?.protocolVersion ?? '-'
            }}</ElDescriptionsItem>
            <ElDescriptionsItem label="Go 版本">
              <span class="font-mono text-xs">{{ ver?.goVersion || '-' }}</span>
            </ElDescriptionsItem>
          </ElDescriptions>
        </ElCard>
      </ElCol>

      <ElCol :xs="24" :lg="12">
        <ElCard shadow="never" class="mb-4">
          <template #header><span class="font-medium">安全说明</span></template>
          <ul class="list-disc pl-5 text-sm leading-8 text-gray-600">
            <li>设备唯一标识由核心硬件派生，重装系统不变，仅更换主板/系统盘才会变化。</li>
            <li>入网令牌只写入本机 setup.json（0600），页面不回显。</li>
            <li>证书与私钥按虚拟网络独立存放于状态目录，权限 0600。</li>
            <li>管理口令连续错 5 次锁定 1 分钟；登录令牌 12 小时有效。</li>
            <li>隧道数据面由 Nebula 提供加密保护。</li>
          </ul>
        </ElCard>
      </ElCol>
    </ElRow>

    <ElRow :gutter="16">
      <ElCol :xs="24" :lg="12">
        <ElCard shadow="never" class="mb-4">
          <template #header><span class="font-medium">修改管理口令</span></template>
          <ElForm label-width="100px">
            <ElFormItem label="原口令">
              <ElInput v-model="oldPin" type="password" show-password placeholder="当前口令" />
            </ElFormItem>
            <ElFormItem label="新口令">
              <ElInput
                v-model="newPin"
                type="password"
                show-password
                placeholder="≥8 位，含大小写/数字/符号中至少三类"
              />
            </ElFormItem>
            <ElFormItem label="确认新口令">
              <ElInput v-model="confirmPin" type="password" show-password placeholder="再次输入新口令" />
            </ElFormItem>
            <ElFormItem>
              <ElButton type="primary" :loading="changing" @click="changePin">修改口令</ElButton>
            </ElFormItem>
          </ElForm>
          <p class="text-xs text-gray-400">
            口令文件权限 0600，仅 root 可读；修改后请妥善保管。
          </p>
        </ElCard>
      </ElCol>

      <ElCol :xs="24" :lg="12">
        <ElCard shadow="never" class="mb-4">
          <template #header><span class="font-medium">回滚到未注册状态</span></template>
          <ElAlert
            type="warning"
            :closable="false"
            show-icon
            title="回滚会清除本机注册信息、入网凭据与隧道证书，并停止所有数据面实例"
            class="mb-3"
          />
          <p class="mb-3 text-xs leading-6 text-gray-500">
            回滚后设备回到「未注册」状态，只能访问注册页；需重新填写控制器地址与入网令牌，
            并在控制面重新审批。设备唯一标识（device-id）与当前管理口令保持不变。
            回滚后可用同一 device-id 在控制面复用原库存记录。
          </p>
          <ElForm label-width="100px">
            <ElFormItem label="当前口令">
              <ElInput v-model="rollbackPin" type="password" show-password placeholder="确认身份" />
            </ElFormItem>
            <ElFormItem label="确认文本">
              <ElInput v-model="rollbackConfirm" placeholder="输入 ROLLBACK" />
            </ElFormItem>
            <ElFormItem>
              <ElButton type="danger" :loading="rollingBack" @click="rollback">一键回滚</ElButton>
            </ElFormItem>
          </ElForm>
        </ElCard>
      </ElCol>
    </ElRow>
  </div>
</template>

<script setup lang="ts">
  import { ElMessage, ElMessageBox } from 'element-plus'
  import {
    changeAgentPin,
    fetchAgentVersion,
    rollbackRegistration,
    type AgentVersionInfo
  } from '@/api/agent'
  import { resetDeviceRegistrationCache } from '@/router/guards/beforeEach'

  defineOptions({ name: 'AgentAbout' })

  const ver = ref<AgentVersionInfo | null>(null)
  const oldPin = ref('')
  const newPin = ref('')
  const confirmPin = ref('')
  const changing = ref(false)
  const rollbackPin = ref('')
  const rollbackConfirm = ref('')
  const rollingBack = ref(false)

  // 与后端 ValidateStrongPassword 一致：≥8 位且至少三类字符
  const strongPassword = (pwd: string): string => {
    if (pwd.length < 8) return '口令至少 8 位'
    if (pwd.length > 64) return '口令不能超过 64 位'
    if (/\s/.test(pwd)) return '口令不能包含空白字符'
    const kinds =
      (/[A-Z]/.test(pwd) ? 1 : 0) +
      (/[a-z]/.test(pwd) ? 1 : 0) +
      (/[0-9]/.test(pwd) ? 1 : 0) +
      (/[^A-Za-z0-9]/.test(pwd) ? 1 : 0)
    if (kinds < 3) return '口令需包含大写、小写、数字、特殊字符中的至少三类'
    return ''
  }

  const changePin = async () => {
    if (!oldPin.value || !newPin.value) {
      ElMessage.warning('请填写原口令与新口令')
      return
    }
    const err = strongPassword(newPin.value)
    if (err) {
      ElMessage.warning(err)
      return
    }
    if (newPin.value !== confirmPin.value) {
      ElMessage.warning('两次输入的新口令不一致')
      return
    }
    changing.value = true
    try {
      await changeAgentPin(oldPin.value, newPin.value)
      oldPin.value = ''
      newPin.value = ''
      confirmPin.value = ''
    } finally {
      changing.value = false
    }
  }

  const rollback = async () => {
    if (rollbackConfirm.value.trim() !== 'ROLLBACK') {
      ElMessage.warning('请输入 ROLLBACK 确认回滚')
      return
    }
    if (!rollbackPin.value) {
      ElMessage.warning('请输入当前管理口令')
      return
    }
    await ElMessageBox.confirm(
      '回滚后本机注册信息、入网凭据与隧道证书将被清除，设备回到未注册状态。是否继续？',
      '确认回滚',
      { type: 'warning', confirmButtonText: '确认回滚', cancelButtonText: '取消' }
    )
    rollingBack.value = true
    try {
      const res = await rollbackRegistration(rollbackPin.value)
      resetDeviceRegistrationCache()
      ElMessage.success(res?.message || '已回滚到未注册状态')
      setTimeout(() => {
        window.location.hash = '#/auth/register-device'
        window.location.reload()
      }, 1200)
    } finally {
      rollingBack.value = false
    }
  }

  onMounted(async () => {
    ver.value = await fetchAgentVersion()
  })
</script>
