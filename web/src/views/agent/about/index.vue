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
            <li>设备唯一标识首次安装生成后不可变，与库存台账对账。</li>
            <li>入网令牌只写入本机 setup.json（0600），页面不回显。</li>
            <li>证书与私钥按虚拟网络独立存放于状态目录，权限 0600。</li>
            <li>本地页 PIN 连续错 5 次锁定 1 分钟；登录令牌 12 小时有效。</li>
            <li>隧道数据面由 Nebula 提供加密保护。</li>
          </ul>
        </ElCard>
      </ElCol>
    </ElRow>

    <ElCard shadow="never">
      <template #header><span class="font-medium">修改本地 PIN</span></template>
      <ElForm label-width="100px" style="max-width: 520px">
        <ElFormItem label="原 PIN">
          <ElInput v-model="oldPin" type="password" show-password placeholder="当前 PIN" />
        </ElFormItem>
        <ElFormItem label="新 PIN">
          <ElInput
            v-model="newPin"
            type="password"
            show-password
            placeholder="6 位数字"
            maxlength="6"
          />
        </ElFormItem>
        <ElFormItem label="确认新 PIN">
          <ElInput
            v-model="confirmPin"
            type="password"
            show-password
            placeholder="再次输入新 PIN"
            maxlength="6"
          />
        </ElFormItem>
        <ElFormItem>
          <ElButton type="primary" :loading="changing" @click="changePin">修改 PIN</ElButton>
        </ElFormItem>
      </ElForm>
      <p class="text-xs text-gray-400">
        修改后请妥善保管新 PIN；PIN 文件权限为 0600，仅 root 可读。
      </p>
    </ElCard>
  </div>
</template>

<script setup lang="ts">
  import { ElMessage } from 'element-plus'
  import { changeAgentPin, fetchAgentVersion, type AgentVersionInfo } from '@/api/agent'

  defineOptions({ name: 'AgentAbout' })

  const ver = ref<AgentVersionInfo | null>(null)
  const oldPin = ref('')
  const newPin = ref('')
  const confirmPin = ref('')
  const changing = ref(false)

  const changePin = async () => {
    if (!oldPin.value || !newPin.value) {
      ElMessage.warning('请填写原 PIN 与新 PIN')
      return
    }
    if (!/^\d{6}$/.test(newPin.value)) {
      ElMessage.warning('新 PIN 必须是 6 位数字')
      return
    }
    if (newPin.value !== confirmPin.value) {
      ElMessage.warning('两次输入的新 PIN 不一致')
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

  onMounted(async () => {
    ver.value = await fetchAgentVersion()
  })
</script>
