<!-- 接口配置：物理网卡信息与 netplan 可视化配置 -->
<template>
  <div class="art-full-height">
    <div class="mb-3 flex items-center justify-between">
      <div>
        <h3 class="text-lg font-semibold">接口配置</h3>
        <p class="mt-1 text-sm text-gray-500">
          展示物理网卡地址/网关/状态，并通过 /etc/netplan 持久化配置
        </p>
      </div>
      <div class="flex items-center gap-2">
        <ElTag v-if="netplan" :type="netplan.available ? 'success' : 'warning'" effect="light">
          {{ netplan.available ? 'netplan 可用' : 'netplan 不可用' }}
        </ElTag>
        <ElButton :loading="loading" @click="load">刷新</ElButton>
        <ElButton type="primary" @click="openCreate">新增/编辑接口</ElButton>
        <ElButton @click="openFiles">Netplan 文件</ElButton>
      </div>
    </div>

    <ElAlert
      v-if="netplan && !netplan.available"
      type="warning"
      :closable="false"
      show-icon
      title="当前系统未安装 netplan，配置会保存到 /etc/netplan，但无法自动生效"
      class="mb-3"
    />

    <ElCard shadow="never">
      <template #header><span class="font-medium">物理网卡</span></template>
      <ElTable :data="rows" border stripe size="small" v-loading="loading">
        <ElTableColumn prop="name" label="网卡名称" width="130" />
        <ElTableColumn label="状态" width="90">
          <template #default="{ row }">
            <ElTag :type="row.state === 'UP' || row.state === 'unknown' ? 'success' : 'info'" size="small">
              {{ row.state || '-' }}
            </ElTag>
          </template>
        </ElTableColumn>
        <ElTableColumn label="IP 地址" min-width="200">
          <template #default="{ row }">
            <span class="font-mono text-xs">{{ (row.addresses || []).join(', ') || '-' }}</span>
          </template>
        </ElTableColumn>
        <ElTableColumn prop="gateway" label="网关地址" width="150" />
        <ElTableColumn label="DHCP" width="80">
          <template #default="{ row }">
            <ElTag :type="row.dhcp4 ? 'success' : 'info'" size="small">{{ row.dhcp4 ? '是' : '否' }}</ElTag>
          </template>
        </ElTableColumn>
        <ElTableColumn prop="mtu" label="MTU" width="80" />
        <ElTableColumn prop="mac" label="MAC" width="160" />
        <ElTableColumn label="配置来源" width="150">
          <template #default="{ row }">{{ row.hasNetplan ? row.source || 'netplan' : '未托管' }}</template>
        </ElTableColumn>
        <ElTableColumn label="操作" width="150" fixed="right">
          <template #default="{ row }">
            <ElButton link type="primary" @click="openEdit(row)">配置</ElButton>
            <ElButton link type="danger" @click="removeInterface(row)">删除配置</ElButton>
          </template>
        </ElTableColumn>
      </ElTable>
    </ElCard>

    <ElDialog v-model="dialog" :title="editing ? '配置网卡' : '新增网卡配置'" width="720px" destroy-on-close>
      <ElForm :model="form" label-width="110px">
        <ElFormItem label="网卡名称">
          <ElInput v-model="form.name" :disabled="editing" placeholder="如 eth0 / enp1s0" />
        </ElFormItem>
        <ElFormItem label="DHCP4">
          <ElSwitch v-model="form.dhcp4" />
          <span class="ml-2 text-xs text-gray-400">开启后由 DHCP 下发地址，静态地址将不生效</span>
        </ElFormItem>
        <ElFormItem label="静态地址">
          <ElInput v-model="form.addresses" type="textarea" :rows="2" placeholder="每行一个，如 192.168.1.10/24" />
        </ElFormItem>
        <ElFormItem label="网关">
          <ElInput v-model="form.gateway" placeholder="如 192.168.1.1" />
        </ElFormItem>
        <ElFormItem label="DNS">
          <ElInput v-model="form.dns" placeholder="多个用逗号分隔，如 223.5.5.5,1.1.1.1" />
        </ElFormItem>
        <ElFormItem label="MTU">
          <ElInputNumber v-model="form.mtu" :min="0" :max="9000" />
          <span class="ml-2 text-xs text-gray-400">留空使用系统默认</span>
        </ElFormItem>
        <ElFormItem label="MAC 地址">
          <ElInput v-model="form.mac" placeholder="可选，如 00:11:22:33:44:55" />
        </ElFormItem>
        <ElFormItem label="可选接口">
          <ElSwitch v-model="form.optional" />
          <span class="ml-2 text-xs text-gray-400">开启后接口不存在时不阻塞启动</span>
        </ElFormItem>
        <ElFormItem label="高级参数">
          <ElInput
            v-model="form.advanced"
            type="textarea"
            :rows="10"
            placeholder="netplan 网卡配置 JSON，可填写任意 netplan 参数"
          />
          <div class="mt-1 text-xs text-gray-400">
            常用字段：dhcp4/dhcp6、addresses、gateway4/gateway6、nameservers、routes、routing-policy、match、set-name、macaddress、mtu、optional
          </div>
        </ElFormItem>
      </ElForm>
      <template #footer>
        <ElButton @click="dialog = false">取消</ElButton>
        <ElButton type="primary" :loading="saving" @click="save">保存并生效</ElButton>
      </template>
    </ElDialog>

    <ElDialog v-model="filesDialog" title="Netplan 配置文件" width="900px" destroy-on-close>
      <div class="mb-2 flex items-center justify-between">
        <span class="text-sm text-gray-500">目录：{{ netplan?.dir || '/etc/netplan' }}</span>
        <div class="flex gap-2">
          <ElInput v-model="newFileName" placeholder="新文件名，如 90-custom.yaml" size="small" style="width: 220px" />
          <ElButton size="small" @click="addFile">新增文件</ElButton>
          <ElButton size="small" type="primary" @click="applyAll">应用全部配置</ElButton>
        </div>
      </div>
      <ElTable :data="netplan?.files || []" border size="small">
        <ElTableColumn prop="name" label="文件名" width="220" />
        <ElTableColumn label="操作" width="180">
          <template #default="{ row }">
            <ElButton link type="primary" @click="editFile(row)">编辑</ElButton>
            <ElButton link type="danger" @click="removeFile(row)">删除</ElButton>
          </template>
        </ElTableColumn>
      </ElTable>
      <div v-if="fileEditing" class="mt-3">
        <div class="mb-1 text-sm font-medium">{{ fileForm.name }}</div>
        <ElInput v-model="fileForm.content" type="textarea" :rows="18" class="font-mono" />
        <div class="mt-2 flex justify-end gap-2">
          <ElButton @click="fileEditing = false">取消</ElButton>
          <ElButton type="primary" :loading="saving" @click="saveFile">保存并生效</ElButton>
        </div>
      </div>
    </ElDialog>
  </div>
</template>

<script setup lang="ts">
  import {
    fetchInterfaces,
    fetchNetplan,
    saveInterface,
    deleteInterface,
    saveNetplanFile,
    deleteNetplanFile,
    applyNetplan,
    type NetInterface,
    type NetplanView,
    type NetplanFile
  } from '@/api/agent-host'
  import { ElMessage, ElMessageBox } from 'element-plus'

  defineOptions({ name: 'AgentNetworkInterfaces' })

  const rows = ref<NetInterface[]>([])
  const netplan = ref<NetplanView | null>(null)
  const loading = ref(false)
  const saving = ref(false)
  const dialog = ref(false)
  const editing = ref(false)
  const filesDialog = ref(false)
  const fileEditing = ref(false)
  const newFileName = ref('90-custom.yaml')
  const fileForm = reactive({ name: '', content: '' })

  const form = reactive({
    name: '',
    dhcp4: false,
    addresses: '',
    gateway: '',
    dns: '',
    mtu: undefined as number | undefined,
    mac: '',
    optional: false,
    advanced: '{}'
  })

  const load = async () => {
    loading.value = true
    try {
      const [list, np] = await Promise.all([fetchInterfaces(), fetchNetplan()])
      rows.value = (list.list || []).filter((x) => x.physical || x.hasNetplan)
      netplan.value = np
    } finally {
      loading.value = false
    }
  }

  const openCreate = () => {
    editing.value = false
    Object.assign(form, {
      name: '',
      dhcp4: false,
      addresses: '',
      gateway: '',
      dns: '',
      mtu: undefined,
      mac: '',
      optional: false,
      advanced: '{}'
    })
    dialog.value = true
  }

  const openEdit = (row: NetInterface) => {
    editing.value = true
    const cfg = row.config || {}
    const ns = (cfg.nameservers as Record<string, any> | undefined)?.addresses || []
    Object.assign(form, {
      name: row.name,
      dhcp4: Boolean(cfg.dhcp4),
      addresses: Array.isArray(cfg.addresses) ? cfg.addresses.join('\n') : '',
      gateway: String(cfg.gateway4 || cfg.gateway6 || ''),
      dns: Array.isArray(ns) ? ns.join(',') : '',
      mtu: cfg.mtu ? Number(cfg.mtu) : undefined,
      mac: String(cfg.macaddress || ''),
      optional: Boolean(cfg.optional),
      advanced: JSON.stringify(cfg, null, 2)
    })
    dialog.value = true
  }

  const buildConfig = () => {
    let cfg: Record<string, any> = {}
    try {
      cfg = JSON.parse(form.advanced || '{}')
    } catch {
      throw new Error('高级参数不是合法 JSON')
    }
    cfg.dhcp4 = form.dhcp4
    const addresses = form.addresses
      .split(/[\n,]/)
      .map((v) => v.trim())
      .filter(Boolean)
    if (addresses.length) cfg.addresses = addresses
    else delete cfg.addresses
    if (form.gateway.trim()) cfg.gateway4 = form.gateway.trim()
    else delete cfg.gateway4
    const dns = form.dns
      .split(/[,\s]/)
      .map((v) => v.trim())
      .filter(Boolean)
    if (dns.length) cfg.nameservers = { addresses: dns }
    else delete cfg.nameservers
    if (form.mtu) cfg.mtu = Number(form.mtu)
    else delete cfg.mtu
    if (form.mac.trim()) cfg.macaddress = form.mac.trim()
    else delete cfg.macaddress
    if (form.optional) cfg.optional = true
    else delete cfg.optional
    return cfg
  }

  const save = async () => {
    if (!form.name.trim()) {
      ElMessage.warning('请填写网卡名称')
      return
    }
    saving.value = true
    try {
      const res = await saveInterface('ethernet', form.name.trim(), buildConfig(), true)
      ElMessage({ type: res.applied ? 'success' : 'warning', message: res.message || '已保存' })
      dialog.value = false
      await load()
    } catch (e: any) {
      ElMessage.error(e?.message || '保存失败')
    } finally {
      saving.value = false
    }
  }

  const removeInterface = async (row: NetInterface) => {
    await ElMessageBox.confirm(`确定删除 ${row.name} 的 netplan 配置？`, '提示', { type: 'warning' })
    const res = await deleteInterface('ethernet', row.name, true)
    ElMessage({ type: res.applied ? 'success' : 'warning', message: res.message || '已删除' })
    await load()
  }

  const openFiles = async () => {
    await load()
    filesDialog.value = true
    fileEditing.value = false
  }

  const editFile = (row: NetplanFile) => {
    fileForm.name = row.name
    fileForm.content = row.content
    fileEditing.value = true
  }

  const addFile = () => {
    if (!newFileName.value.trim()) {
      ElMessage.warning('请填写文件名')
      return
    }
    fileForm.name = newFileName.value.trim()
    fileForm.content = `network:\n  version: 2\n  renderer: networkd\n  ethernets: {}\n`
    fileEditing.value = true
  }

  const saveFile = async () => {
    saving.value = true
    try {
      const res = await saveNetplanFile(fileForm.name, fileForm.content, true)
      ElMessage({ type: res.applied ? 'success' : 'warning', message: res.message || '已保存' })
      fileEditing.value = false
      await load()
    } catch (e: any) {
      ElMessage.error(e?.message || '保存失败')
    } finally {
      saving.value = false
    }
  }

  const removeFile = async (row: NetplanFile) => {
    await ElMessageBox.confirm(`确定删除 ${row.name}？`, '提示', { type: 'warning' })
    const res = await deleteNetplanFile(row.name, true)
    ElMessage({ type: res.applied ? 'success' : 'warning', message: res.message || '已删除' })
    await load()
  }

  const applyAll = async () => {
    const res = await applyNetplan()
    ElMessage({ type: res.applied ? 'success' : 'warning', message: res.message || '已处理' })
    if (res.output) ElMessage.info({ message: res.output.slice(0, 300), duration: 5000 })
    await load()
  }

  onMounted(load)
</script>
