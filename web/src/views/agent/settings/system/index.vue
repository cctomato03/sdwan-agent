<!-- 本机设置：时间、时区、NTP、设备名称、全局 DNS -->
<template>
  <div class="art-page-scroll">
    <div class="mb-3">
      <h3 class="text-lg font-semibold">本机设置</h3>
      <p class="mt-1 text-sm text-gray-500">查看和修改系统时间、时区、NTP、设备名称与全局 DNS</p>
    </div>

    <ElRow :gutter="16">
      <ElCol :xs="24" :lg="12" class="setting-col">
        <ElCard shadow="never" class="mb-4 setting-card">
          <template #header><span class="font-medium">时间与时区</span></template>
          <ElDescriptions :column="1" border class="mb-4">
            <ElDescriptionsItem label="当前时间">{{ settings?.time || '-' }}</ElDescriptionsItem>
            <ElDescriptionsItem label="当前时区">{{ settings?.timezone || '-' }}</ElDescriptionsItem>
          </ElDescriptions>
          <ElForm label-width="90px" class="setting-form">
            <ElFormItem label="修改时间">
              <div class="setting-row">
                <ElDatePicker v-model="timeValue" type="datetime" placeholder="选择日期时间" class="setting-input" />
                <ElButton class="setting-action" type="primary" :disabled="!settings?.canSetTime" @click="saveTime">保存</ElButton>
              </div>
            </ElFormItem>
            <ElFormItem label="修改时区">
              <div class="setting-row">
                <ElSelect v-model="tzValue" filterable allow-create class="setting-input">
                  <ElOption v-for="tz in timezones" :key="tz" :label="tz" :value="tz" />
                </ElSelect>
                <ElButton class="setting-action" type="primary" @click="saveTz">保存</ElButton>
              </div>
            </ElFormItem>
          </ElForm>
          <ElAlert
            v-if="settings && !settings.canSetTime"
            type="info"
            :closable="false"
            show-icon
            title="当前进程无权限修改系统时间，请联系管理员以 root 运行 Agent"
          />
        </ElCard>

        <ElCard shadow="never" class="mb-4 setting-card">
          <template #header><span class="font-medium">设备名称</span></template>
          <ElForm label-width="90px" class="setting-form">
            <ElFormItem label="主机名">
              <div class="setting-row">
                <ElInput v-model="hostnameValue" placeholder="如 branch-sh-01" class="setting-input" />
                <ElButton class="setting-action" type="primary" @click="saveHostname">保存</ElButton>
              </div>
            </ElFormItem>
          </ElForm>
        </ElCard>
      </ElCol>

      <ElCol :xs="24" :lg="12" class="setting-col">
        <ElCard shadow="never" class="mb-4 setting-card">
          <template #header><span class="font-medium">NTP 时间同步</span></template>
          <ElForm label-width="90px" class="setting-form">
            <ElFormItem label="启用 NTP">
              <div class="setting-row">
                <ElSwitch v-model="ntpEnabled" />
                <span class="setting-hint">开启后由系统时间服务对外同步</span>
              </div>
            </ElFormItem>
            <ElFormItem label="NTP 服务器">
              <div class="setting-row">
                <ElInput v-model="ntpServers" placeholder="多个用逗号分隔，如 ntp.aliyun.com" class="setting-input" />
                <ElButton class="setting-action" type="primary" @click="saveNTP">保存</ElButton>
              </div>
            </ElFormItem>
          </ElForm>
        </ElCard>

        <ElCard shadow="never" class="mb-4 setting-card">
          <template #header><span class="font-medium">全局 DNS</span></template>
          <ElForm label-width="90px" class="setting-form">
            <ElFormItem label="DNS 服务器">
              <div class="setting-row setting-row--top">
                <ElInput
                  v-model="dnsValue"
                  type="textarea"
                  :rows="3"
                  placeholder="多个用逗号或换行分隔，如 223.5.5.5,1.1.1.1"
                  class="setting-input"
                />
                <ElButton class="setting-action" type="primary" @click="saveDNS">保存 DNS</ElButton>
              </div>
            </ElFormItem>
            <ElFormItem>
              <span class="setting-hint">写入 {{ settings?.dnsFile || '/etc/resolv.conf' }}</span>
            </ElFormItem>
          </ElForm>
        </ElCard>
      </ElCol>
    </ElRow>
  </div>
</template>

<script setup lang="ts">
  import {
    fetchSettings,
    setSystemTime,
    setTimezone,
    setNTP,
    setHostname,
    setDNS,
    type SystemSettings
  } from '@/api/agent-host'
  import { ElMessage } from 'element-plus'

  defineOptions({ name: 'AgentSettingsSystem' })

  const loading = ref(false)
  const settings = ref<SystemSettings | null>(null)
  const timeValue = ref<Date | null>(null)
  const tzValue = ref('')
  const hostnameValue = ref('')
  const ntpEnabled = ref(false)
  const ntpServers = ref('')
  const dnsValue = ref('')

  const timezones = [
    'Asia/Shanghai',
    'Asia/Hong_Kong',
    'Asia/Tokyo',
    'Asia/Singapore',
    'UTC',
    'Europe/London',
    'Europe/Berlin',
    'America/New_York',
    'America/Los_Angeles'
  ]

  const load = async () => {
    loading.value = true
    try {
      const s = await fetchSettings()
      settings.value = s
      tzValue.value = s.timezone
      hostnameValue.value = s.hostname
      ntpEnabled.value = s.ntpEnabled
      ntpServers.value = (s.ntpServers || []).join(',')
      dnsValue.value = (s.dns || []).join(',')
      const d = new Date(s.time.replace(' ', 'T'))
      timeValue.value = Number.isNaN(d.getTime()) ? new Date() : d
    } finally {
      loading.value = false
    }
  }

  const pad = (n: number) => String(n).padStart(2, '0')
  const fmtDate = (d: Date) =>
    `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`

  const saveTime = async () => {
    if (!timeValue.value) return
    const res = await setSystemTime(fmtDate(timeValue.value))
    settings.value = res
  }

  const saveTz = async () => {
    if (!tzValue.value) return
    const res = await setTimezone(tzValue.value)
    settings.value = res
  }

  const saveHostname = async () => {
    const res = await setHostname(hostnameValue.value)
    settings.value = res
    ElMessage.success('设备名称已修改')
  }

  const saveNTP = async () => {
    const servers = ntpServers.value
      .split(/[,\s]/)
      .map((v) => v.trim())
      .filter(Boolean)
    const res = await setNTP(ntpEnabled.value, servers)
    settings.value = res
  }

  const saveDNS = async () => {
    const servers = dnsValue.value
      .split(/[,\s]/)
      .map((v) => v.trim())
      .filter(Boolean)
    if (!servers.length) {
      ElMessage.warning('至少填写一个 DNS 地址')
      return
    }
    const res = await setDNS(servers)
    settings.value = res
  }

  onMounted(load)
</script>

<style scoped lang="scss">
  // 四个设置卡片：控件与保存按钮在网格中左对齐、纵向对齐
  .setting-col {
    display: flex;
    flex-direction: column;
  }
  .setting-card :deep(.el-card__body) {
    display: flex;
    flex-direction: column;
  }
  .setting-form {
    :deep(.el-form-item) {
      margin-bottom: 18px;
    }
    :deep(.el-form-item__label) {
      line-height: 32px;
    }
    :deep(.el-form-item__content) {
      display: block;
    }
  }
  .setting-row {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    align-items: center;
  }
  .setting-row--top {
    align-items: flex-start;
  }
  .setting-input {
    flex: 1 1 200px;
    min-width: 0;
  }
  .setting-action {
    flex: 0 0 auto;
    width: 92px;
  }
  .setting-hint {
    font-size: 12px;
    color: var(--art-gray-500);
    line-height: 32px;
  }
</style>
