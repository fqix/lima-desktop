import type { ReactNode } from 'react'

// Text in both languages given by the backend (lima.Text).
export interface LocalizedText {
  zh: string
  en: string
}

// The Chinese messages. This table also defines the structure of the messages: other languages
// (see en.tsx) have to provide exactly the same keys, and a missing key or mismatched
// parameters fail the type check. Messages with parameters, or that vary with a count, are
// written as functions.
export const zh = {
  common: {
    cancel: '取消',
    close: '关闭',
    create: '创建',
    delete: '删除',
    deleteEllipsis: '删除…',
    refresh: '刷新',
    copy: '复制',
    copyContent: '复制内容',
    save: '保存',
    browse: '浏览',
    back: '上一步',
    next: '下一步',
    name: '名称',
    status: '状态',
    spec: '规格',
    actions: '操作',
    none: '无',
    noOutput: '（没有输出）',
    unknownReason: '未知原因',
    templateDefault: '模板默认',
    listSeparator: '、',
    cpuCount: 'CPU 核数',
    memoryGiB: '内存（GiB）',
    diskGiB: '磁盘（GiB）',
    validated: '校验通过',
    validationFailed: '校验没有通过',
    confirmPrefix: '输入',
    confirmSuffix: '以确认',
    openFilePicker: '打开文件选择框',
    limactlMissing: '找不到可用的 limactl',
    // The title of the notice for a failed operation. When the action name ends in a Latin letter
    // or a digit (usually an instance name), a space goes in between.
    failed: (action: string) => (/[\x21-\x7e]$/.test(action) ? `${action} 失败` : `${action}失败`),
    localized: (text: LocalizedText) => text.zh,
  },

  language: {
    label: '语言',
    system: '跟随系统',
  },

  nav: {
    resources: '资源',
    system: '系统',
    instances: '实例',
    kubernetes: 'Kubernetes',
    disks: '磁盘',
    networks: '网络',
    diagnostics: '诊断与维护',
    settings: '设置',
    detecting: '正在检测 limactl…',
    unavailable: 'limactl 不可用',
  },

  // Messages that occur on several pages, such as instance states and operations.
  instance: {
    status: {
      Running: '运行中',
      Stopped: '已停止',
      Broken: '已损坏',
    },
    missing: '不存在',
    // The start steps Lima reports (in English). Known ones are translated to Chinese, unknown ones
    // are shown as they are.
    progressStep: (description: string): string => {
      switch (description.toLowerCase()) {
        case 'ssh connection':
          return '等待 SSH 连接'
        case 'user session to be ready for ssh':
          return '等待用户会话就绪'
        case 'persistent ssh controlmaster':
          return '建立 SSH 持久连接'
        case 'systemd to be available':
          return '等待 systemd 就绪'
        case 'containerd binaries to be installed':
          return '安装 containerd'
        case 'kubeadm to be installed':
          return '安装 kubeadm、kubelet 和 kubectl'
        case 'kubernetes images to be pulled':
          return '拉取 Kubernetes 镜像'
        case 'kubeadm to be completed':
          return '执行 kubeadm'
        case 'kubernetes cluster to be running':
          return '等待集群启动'
        case 'coredns deployment to be running':
          return '等待 CoreDNS 就绪（网络插件拉取镜像期间会停在这里）'
        case 'guest agent to be running':
          return '等待 guest agent 就绪'
        case 'boot scripts to be finished':
          return '等待启动脚本结束'
        default:
          return description
      }
    },
    // Values of operations in the backend -> UI text.
    operations: {
      starting: '启动中',
      stopping: '停止中',
      restarting: '重启中',
      deleting: '删除中',
      creating: '创建中',
      cloning: '克隆中',
      renaming: '重命名中',
      resetting: '重置中',
      editing: '保存配置中',
      updating: '更新中',
      snapshotting: '处理快照中',
    },
    roles: {
      'control-plane': '控制面',
      worker: '工作节点',
    },
    start: '启动',
    stop: '停止',
    restart: '重启',
    terminal: '终端',
    disk: (size: string) => `磁盘 ${size}`,
    copySSH: { action: '复制 SSH 命令', done: '已复制 SSH 命令' },
  },

  instances: {
    title: '实例',
    count: (count: number) => `共 ${count} 个`,
    create: '新建实例',
    loadFailed: '读取实例列表失败',
    installHint: (command: ReactNode): ReactNode => <>请先安装 Lima（例如 {command}），然后重新打开本应用。</>,
    loading: '正在加载实例…',
    emptyTitle: '还没有实例',
    emptyHint: '从模板新建一个虚拟机，几分钟后就能用。',
    // Action names; on failure they are combined with the Chinese for "failed".
    actions: {
      start: (name: string) => `启动 ${name}`,
      stop: (name: string) => `停止 ${name}`,
      restart: (name: string) => `重启 ${name}`,
      openShell: (name: string) => `打开 ${name} 的终端`,
      tunnel: (name: string) => `为 ${name} 建立隧道`,
      screenshot: (name: string) => `截取 ${name} 的屏幕`,
      protect: (name: string) => `保护 ${name}`,
      unprotect: (name: string) => `取消保护 ${name}`,
      enableAutostart: (name: string) => `为 ${name} 启用开机自启`,
      disableAutostart: (name: string) => `为 ${name} 停用开机自启`,
      delete: (name: string) => `删除 ${name}`,
      factoryReset: (name: string) => `重置 ${name}`,
      forceStop: (name: string) => `强制停止 ${name}`,
      clone: (name: string) => `克隆 ${name}`,
      rename: (name: string) => `重命名 ${name}`,
      edit: (name: string) => `修改 ${name} 的配置`,
      create: (name: string) => `创建 ${name}`,
      copyFiles: '拷贝文件',
    },
    // The notices after a successful operation.
    done: {
      protected: (name: string) => `已保护 ${name}`,
      unprotected: (name: string) => `已取消保护 ${name}`,
      autostartEnabled: (name: string) => `${name} 已设为开机自启`,
      autostartDisabled: (name: string) => `${name} 已取消开机自启`,
      deleted: (name: string) => `已删除 ${name}`,
      factoryReset: (name: string) => `${name} 已恢复出厂设置`,
      cloned: (name: string) => `已克隆为 ${name}`,
      renamed: (name: string) => `已重命名为 ${name}`,
      edited: (name: string) => `${name} 的配置已更新`,
      created: (name: string) => `${name} 已创建`,
      createdAndStarted: (name: string) => `${name} 已创建并启动`,
      filesCopied: '文件拷贝完成',
    },
    tunnelTitle: (name: string) => `${name} 的 SOCKS 隧道`,
    tunnelDescription: '隧道已建立，实例停止后自动断开。',
    screenshotTitle: (name: string) => `${name} 的屏幕截图`,
    copyOutputTitle: '文件拷贝输出',
    deleteTitle: (name: string) => `删除实例 ${name}？`,
    deleteDescription: (size: string) => `实例的磁盘（${size}）和其中的所有数据会一并删除，无法恢复。`,
    factoryResetTitle: (name: string) => `把 ${name} 恢复出厂设置？`,
    factoryResetDescription: '实例会回到刚创建时的状态，磁盘上的所有改动都会丢失，无法恢复。实例的配置保留。',
    factoryResetConfirm: '恢复出厂设置',
    forceStopTitle: (name: string) => `强制停止 ${name}？`,
    forceStopDescription: '相当于直接断电：虚拟机里没写入磁盘的数据会丢失。只有正常停止没有反应时才需要这样做。',
    forceStopConfirm: '强制停止',
  },

  limaInstall: {
    download: (version: string) => `下载 Lima ${version}`,
    // host is the domain of the download address, size the size of the archive (null when
    // unknown), dir the directory it is kept in.
    hint: (host: string, size: string | null, dir: ReactNode): ReactNode => (
      <>
        从 {host} 下载官方发布的压缩包{size && `（约 ${size}）`}，校验后解压到 {dir}。不需要管理员权限，也不改动系统的其他位置。
      </>
    ),
    downloading: '正在下载 Lima…',
    extracting: '正在解压…',
    progress: (done: string, total: string) => `${done} / ${total}`,
    failed: '下载 Lima 失败',
    retry: '重试',
    // When the app can do the download, installing by hand is only the alternative.
    manualHint: (command: ReactNode): ReactNode => <>也可以自己安装（例如 {command}），然后重新打开本应用。</>,
    linuxNote: '在 Linux 上，Lima 用 QEMU 运行虚拟机，需要另外安装 QEMU。',
    windowsNote: '在 Windows 上，Lima 通过 WSL2 运行虚拟机，需要系统已经启用 WSL2。',
  },

  row: {
    viewDetail: '查看详情',
    clusterBadge: (cluster: string, role: string) => `Kubernetes 集群 ${cluster} 的${role}`,
    protectedHint: '受保护的实例不能删除',
    protected: '受保护',
    moreActions: (name: string) => `${name} 的更多操作`,
    forceStop: '强制停止…',
    openSystemTerminal: '在系统终端中打开',
    copyFiles: '拷贝文件…',
    tunnel: '建立 SOCKS 隧道',
    screenshot: '截图',
    edit: '编辑配置…',
    clone: '克隆…',
    rename: '重命名…',
    snapshot: '快照…',
    unprotect: '取消保护',
    protect: '保护（禁止删除）',
    autostartOn: '启用开机自启',
    autostartOff: '停用开机自启',
    factoryReset: '恢复出厂设置…',
  },

  detail: {
    allInstances: '全部实例',
    clusterButton: (cluster: string, role: string) => `集群 ${cluster} · ${role}`,
    goneTitle: (name: string) => `实例 ${name} 已经不存在`,
    goneDescription: '它可能已被删除或重命名。',
    tabs: {
      overview: '概览',
      logs: '日志',
      terminal: '终端',
      config: '配置',
    },
    loadFailed: (error: string) => `读取实例信息失败：${error}`,
    terminalNeedsRunning: '实例运行后才能打开终端。',
    basic: '基本信息',
    virtualization: '虚拟化',
    hostname: '主机名',
    limaVersion: 'Lima 版本',
    guestUser: '登录用户',
    guestUserValue: (user: string, home: string) => `${user}（${home}）`,
    mountType: '挂载方式',
    defaultValue: '默认',
    protection: '保护',
    protectedYes: '已保护，不能删除',
    protectedNo: '未保护',
    process: '进程',
    notRunning: '未运行',
    dir: '实例目录',
    message: '使用提示',
    messageHint: '来自实例的模板',
    clusterNotesHint: (cluster: string) => `集群 ${cluster} 的控制面`,
    clusterNotes:
      '要在本机用 kubectl 连接这个集群，请到集群页点「连接」：那里的 kubeconfig 用的是宿主机上转发出来的 API 端口。模板自带的提示指向实例目录里的 kubeconfig，那个文件里写的是虚拟机内的 6443 端口，在本机通常连不上。',
    openCluster: (cluster: string) => `打开集群 ${cluster}`,
    errorsTitle: '实例有问题',
    mounts: '挂载目录',
    mountsCount: (count: number) => `${count} 个`,
    noMounts: '没有挂载宿主机目录。',
    writable: '可写',
    readOnly: '只读',
    forwards: '端口转发规则',
    forwardsHint: '没有列出的端口按同端口号转发到 127.0.0.1',
    noForwards: '没有自定义规则。',
    forwardIgnored: (guest: string) => `${guest}  不转发`,
    forward: (host: string, guest: string, proto: string) => `宿主机 ${host}  →  虚拟机 ${guest}${proto}`,
    networks: '网络',
    networksCount: (count: number) => `${count} 个额外网络`,
    noNetworks: '只有默认的用户态网络。',
    disks: '附加磁盘',
    disksCount: (count: number) => `${count} 块`,
    configHint: '实例目录里的 lima.yaml，只读。要修改请用实例菜单里的"编辑配置"。',
    configLoadFailed: (error: string) => `读取配置失败：${error}`,
    copyConfig: { action: '复制配置', done: '已复制配置' },
  },

  logs: {
    // What each log file is for, shown in the select.
    hints: {
      'ha.stderr.log': '宿主代理日志（启动过程、端口转发、报错）',
      'ha.stdout.log': '宿主代理事件（JSON）',
      'serial.log': '虚拟机串口输出（内核与启动信息）',
      'serialp.log': '虚拟机串口输出（PCI）',
      'serialv.log': '虚拟机串口输出（virtio）',
    },
    file: '日志文件',
    reading: '正在读取…',
    noFiles: '没有日志文件',
    follow: '跟随最新',
    showDebug: '显示 debug',
    lines: (count: number) => `${count} 行`,
    readFailed: (error: string) => `读取日志失败：${error}`,
    empty: '这个实例还没有日志，启动一次之后才会生成。',
  },

  terminal: {
    ended: '会话已结束',
    openFailed: (error: string) => `无法打开终端：${error}`,
    reconnect: '重新连接',
  },

  nameDialog: {
    required: '请输入名称',
    invalid: '只能包含字母和数字，中间可以用 . _ - 分隔',
    duplicate: '已有同名实例',
    cloneTitle: (name: string) => `克隆 ${name}`,
    renameTitle: (name: string) => `重命名 ${name}`,
    cloneDescription: '复制出一个配置和磁盘内容都相同的新实例，原实例不受影响。',
    renameDescription: '实例需要处于停止状态。重命名后 SSH 主机名也会随之变化。',
    newName: '新名称',
    clone: '克隆',
    rename: '重命名',
  },

  mounts: {
    title: '挂载目录',
    none: '不挂载任何目录',
    custom: '只挂载下面指定的目录',
    path: (index: number) => `挂载目录 ${index}`,
    pathPlaceholder: '/Users/me/projects 或 ~/projects',
    writable: '可写',
    remove: (index: number) => `移除挂载目录 ${index}`,
    add: '添加目录',
    empty: '至少添加一个挂载目录',
    notAbsolute: '挂载目录必须是绝对路径或以 ~ 开头',
    badChars: '挂载目录里不能包含逗号或冒号',
    setExpressions: '高级：yq 表达式（一行一个，对应 --set）',
  },

  copyDialog: {
    hostRequired: '请填写本机路径',
    hostNotAbsolute: '本机路径必须是绝对路径',
    guestRequired: '请填写实例内的路径',
    title: (name: string) => `与 ${name} 拷贝文件`,
    description: '实例内的相对路径以登录用户的主目录为起点。',
    upload: '从本机拷到实例',
    download: '从实例拷到本机',
    hostSource: '本机上的文件或目录',
    hostTarget: '保存到本机的位置',
    pickSource: '选择要拷贝的文件或目录',
    pickTarget: '选择保存位置',
    guestTarget: '实例内的目标路径',
    guestSource: '实例内的文件或目录',
    recursive: '递归拷贝目录',
    copying: '拷贝中…',
    copy: '拷贝',
  },

  editDialog: {
    cpusInvalid: 'CPU 核数必须是正整数',
    memoryInvalid: '内存必须大于 0',
    diskInvalid: '磁盘必须大于 0',
    diskShrink: '磁盘只能扩大，不能缩小',
    title: (name: string) => `编辑 ${name} 的配置`,
    description: '修改在下次启动时生效；实例需要处于停止状态。',
    keepMounts: '保持现有挂载不变',
  },

  snapshot: {
    action: {
      create: (tag: string) => `创建快照 ${tag}`,
      apply: (tag: string) => `恢复快照 ${tag}`,
      delete: (tag: string) => `删除快照 ${tag}`,
    },
    done: {
      create: (tag: string) => `创建快照完成：${tag}`,
      apply: (tag: string) => `恢复快照完成：${tag}`,
      delete: (tag: string) => `删除快照完成：${tag}`,
    },
    tagInvalid: '只能包含字母、数字和 . _ -',
    tagDuplicate: '已有同名快照',
    title: (name: string) => `${name} 的快照`,
    description: '保存实例当前的磁盘状态，之后可以恢复到这个时间点。',
    loadFailed: '无法读取快照',
    unsupported: (vmType: string) => `${vmType} 驱动不支持快照。`,
    empty: '还没有快照。',
    restore: '恢复',
    newSnapshot: '新建快照',
    tagPlaceholder: '快照名，例如 before-upgrade',
  },

  wizard: {
    steps: ['模板', '规格', '挂载与网络', '确认'],
    // Template categories. The keys are the subheadings of the Lima template README, the values
    // their names in the UI.
    categories: {
      Default: '默认',
      'Linux distributions': 'Linux 发行版',
      'Container engines': '容器引擎',
      'Container orchestration': 'Kubernetes 与编排',
      'Container image builders': '镜像构建',
      'Non-Linux': '非 Linux 系统',
      'Alternative package managers': '包管理器',
      'Optional feature enablers': '功能示例',
    },
    categoryAll: '全部',
    categoryRecommended: '推荐',
    categoryOther: '其他',
    containerd: {
      user: '用户级（rootless）',
      system: '系统级',
      'user+system': '用户级 + 系统级',
      none: '不安装',
    },
    loadTemplates: '读取模板列表',
    readTemplate: (template: string) => `读取模板 ${template}`,
    nameRequired: '请输入实例名称',
    nameInvalid: '名称只能包含字母和数字，中间可以用 . _ - 分隔',
    nameDuplicate: '已有同名实例',
    templateRequired: '请选择一个模板',
    yamlRequired: '请填写模板内容',
    cpusInvalid: 'CPU 核数必须是正整数',
    memoryInvalid: '内存必须是正数',
    diskInvalid: '磁盘必须是正数',
    paramInvalid: (line: string) => `模板参数要写成"名称=值"：${line}`,
    title: '新建实例',
    description: '从模板创建一个 Lima 虚拟机。没填的项沿用模板的默认值。',
    nameLabel: '实例名称',
    namePlaceholder: '例如 dev、k8s-node1',
    builtin: '内置模板',
    customYaml: '自定义 YAML',
    filterLabel: '筛选模板',
    filterPlaceholder: (count: number) => `在 ${count} 个模板里搜索名称或说明，例如 docker、kubernetes、fedora`,
    loadingTemplates: '正在读取模板列表…',
    categoriesLabel: '模板分类',
    templatesLabel: '模板',
    recommended: '推荐',
    noMatch: '没有匹配的模板',
    selected: '已选：',
    yamlLabel: '模板内容',
    useTemplate: (template: string) => `以模板 ${template} 的内容为起点`,
    vmType: '虚拟化方式',
    arch: 'CPU 架构',
    hostArch: (arch: string) => `${arch}（本机）`,
    rosetta: '启用 Rosetta',
    rosettaHint: '在 Apple 芯片上运行 x86_64 程序；只对 vz 虚拟化方式有效。',
    plain: '纯净模式',
    plainHint: '关闭目录挂载、端口转发、containerd 等集成，得到一台普通的虚拟机。',
    defaultMounts: '沿用模板的默认挂载（通常是只读挂载主目录）',
    mountType: '挂载方式',
    networks: '额外网络（一行一个）',
    portForwards: '端口转发（宿主:虚拟机，一行一个）',
    params: '模板参数（名称=值，一行一个）',
    startAfter: '创建后立即启动（首次启动要下载镜像，可能需要几分钟）',
    validating: '校验中…',
    validate: '让 limactl 校验模板和参数',
    createAndStart: '创建并启动',
    defaultWithValue: (value: number) => `模板默认（通常 ${value}）`,
    summary: {
      name: '名称',
      source: '来源',
      sourceTemplate: (template: string) => `模板 ${template}`,
      cpu: 'CPU',
      cores: (count: number) => `${count} 核`,
      memory: '内存',
      disk: '磁盘',
      rosetta: 'Rosetta',
      rosettaOn: '启用',
      rosettaOff: '不启用',
      yes: '是',
      no: '否',
      noMounts: '不挂载',
      mountWritable: (path: string) => `${path}（可写）`,
      mountReadOnly: (path: string) => `${path}（只读）`,
      networks: '额外网络',
      portForwards: '端口转发',
      params: '模板参数',
      set: 'yq 表达式',
    },
  },

  k8s: {
    count: (count: number) => `共 ${count} 个集群`,
    create: '新建集群',
    emptyTitle: '还没有集群',
    emptyHint: '用 kubeadm 创建一个多节点的 Kubernetes 集群：一个控制面加若干工作节点，每个节点是一台 Lima 虚拟机。',
    footnote: '这里只列出由本应用创建的集群。集群基于 Lima 自带的 k8s 模板（kubeadm）搭建，网络、存储和入口组件在创建时选择。',
    // Values of phase in the backend -> UI text.
    phases: {
      creating: '创建中',
      scaling: '调整节点中',
      starting: '启动中',
      stopping: '停止中',
      resetting: '重置中',
      deleting: '删除中',
    },
    // The line on the card while an operation runs: the phase plus the elapsed time.
    busy: (phase: string, elapsed: string) => `${phase} · 已用时 ${elapsed}`,
    progress: {
      title: '操作进度',
      viewLogs: '查看日志',
      // The states of a step, for screen readers.
      states: { done: '已完成', current: '进行中', failed: '失败', pending: '待执行' },
      firstRunHint: '首次创建要下载系统镜像并安装 Kubernetes，通常需要几分钟。',
    },
    // The backend gives the ID of a step and what it works on (instance names or a component
    // kind); this turns them into one line of the checklist.
    step: (id: string, args: string[]): string => {
      switch (id) {
        case 'prepare-control-plane':
          return '准备'
        case 'create-control-plane':
          return `创建并启动控制面 ${args[0]}`
        case 'wait-control-plane':
          return `等待控制面 ${args[0]} 就绪`
        case 'install-addon':
          return args[0] === 'csi' ? '安装存储（CSI）组件' : '安装 Ingress 组件'
        case 'prepare-workers':
          return '准备'
        case 'request-join-token':
          return '向控制面申请加入令牌'
        case 'join-workers':
          // The names come in the order the nodes were registered; show them by number.
          return `创建并加入 ${args.length} 个工作节点：${[...args].sort((a, b) => a.localeCompare(b, undefined, { numeric: true })).join('、')}`
        case 'remove-worker':
          return `移除工作节点 ${args[0]}`
        case 'start-control-plane':
          return `启动控制面 ${args[0]}`
        case 'start-workers':
          return '启动工作节点'
        case 'stop-workers':
          return '停止工作节点'
        case 'stop-control-plane':
          return `停止控制面 ${args[0]}`
        case 'delete-instances':
          return '删除集群的全部实例'
        default:
          return id
      }
    },
    actions: {
      readNodes: (name: string) => `读取 ${name} 的节点`,
      resume: (name: string) => `继续创建集群 ${name}`,
      removeWorker: (worker: string) => `移除节点 ${worker}`,
      reset: (name: string) => `重置集群 ${name}`,
      delete: (name: string) => `删除集群 ${name}`,
      forget: (name: string) => `移除集群 ${name} 的记录`,
      start: (name: string) => `启动集群 ${name}`,
      stop: (name: string) => `停止集群 ${name}`,
      addWorkers: (name: string) => `给集群 ${name} 增加节点`,
      create: (name: string) => `创建集群 ${name}`,
    },
    done: {
      forgotten: '已移除记录',
      addingWorkers: (count: number) => `已开始增加 ${count} 个工作节点`,
      creating: (name: string) => `已开始创建集群 ${name}`,
    },
    nodesTitle: (name: string) => `${name} 的节点（kubectl get nodes -o wide）`,
    removeWorkerTitle: (worker: string) => `移除工作节点 ${worker}？`,
    removeWorkerDescription: '节点会从集群里摘掉，对应的虚拟机和它的磁盘一并删除，无法恢复。节点上的 Pod 不会被事先驱逐。',
    removeWorkerConfirm: '移除节点',
    resetTitle: (name: string) => `重置集群 ${name}？`,
    resetDescription: (count: number) =>
      `集群的 ${count} 台虚拟机和它们的磁盘会全部删除，再按原来的设置（版本、节点、组件、API 端口）重新创建。集群里的所有数据无法恢复，连接信息（kubeconfig）也会更换。`,
    resetConfirm: '重置集群',
    deleteTitle: (name: string) => `删除集群 ${name}？`,
    deleteDescription: (count: number) => `集群的 ${count} 台虚拟机和它们的磁盘会全部删除，集群里的所有数据无法恢复。`,
    deleteConfirm: '删除集群',
    forgetTitle: (name: string) => `只移除集群 ${name} 的记录？`,
    forgetDescription: '不会删除任何虚拟机，只是不再把它们当作一个集群来显示和管理。',
    forgetConfirm: '移除记录',
    defaultRelease: '默认版本',
    incomplete: '创建未完成',
    resume: '继续创建',
    resumeHint: '从上次停下的地方接着做：缺的虚拟机补建，没装完的等它装完，然后补装组件、补齐工作节点。',
    // A reset that stopped before all the old VMs were deleted.
    resetIncomplete: '重置未完成',
    resumeReset: '继续重置',
    resumeResetHint: '原来的虚拟机还没有删完：接着删除剩下的，再重新创建集群。',
    nodesRunning: (running: number, total: number) => `${running}/${total} 个节点运行中`,
    connect: '连接',
    moreActions: (name: string) => `集群 ${name} 的更多操作`,
    showNodes: '查看节点状态',
    addWorkers: '增加工作节点…',
    reset: '重置集群…',
    forget: '只移除记录…',
    delete: '删除集群…',
    lastError: '上一次操作失败',
    role: '角色',
    vm: '虚拟机',
    viewVM: '查看虚拟机详情',
    remove: '移除',
    customComponent: '自定义',
    mirrors: '镜像加速',
    size: (cpus: number | string, memoryGiB: number | string, diskGiB: number | string) =>
      `${cpus} CPU · ${memoryGiB} GiB · ${diskGiB} GiB 磁盘`,
    addWorkersTitle: (name: string) => `给 ${name} 增加工作节点`,
    // size is the size of the workers; empty when an old cluster record has none.
    addWorkersDescription: (size: string) =>
      `新节点沿用创建集群时的工作节点规格${size ? `（${size}）` : ''}，创建完成后自动加入集群。`,
    addWorkersCount: '增加的数量',
    add: '增加',
  },

  connect: {
    title: (name: string) => `连接集群 ${name}`,
    description: '集群的管理员 kubeconfig 已导出到本机，apiserver 通过宿主机端口转发访问，在本机任何终端里都能用 kubectl 连接。',
    exportFailed: '无法导出 kubeconfig',
    needsRunning: '控制面需要处于运行状态，并且已经完成初始化。',
    stepExport: '在当前终端里启用这个集群',
    stepVerify: '验证连接',
    stepOneOff: '或者不改环境变量，单条命令指定 kubeconfig',
    apiAddress: 'API 地址',
    filePath: '文件位置',
    hide: '隐藏 kubeconfig 内容',
    show: '查看 kubeconfig 内容',
    secretWarning: '内容包含管理员证书和私钥，不要随意分享。',
    exporting: '正在导出 kubeconfig…',
    copyCommand: { action: '复制命令', done: '已复制命令' },
    copyKubeconfig: { action: '复制 kubeconfig 内容', done: '已复制 kubeconfig 内容' },
  },

  clusterWizard: {
    steps: ['基本信息', '节点', '组件', '模板', '确认'],
    kinds: {
      cni: { title: '网络插件（CNI）', short: '网络插件', hint: '必选。随控制面一起安装，决定 Pod 之间如何互通。' },
      csi: { title: '存储（CSI）', short: '存储', hint: '可选。提供 StorageClass，让 PVC 能自动分配存储。' },
      ingress: { title: '入口（Ingress）', short: '入口', hint: '可选。把集群里的 HTTP 服务暴露出来。' },
    },
    presetAliyun: '阿里云（minikube 国内镜像）',
    loadCatalog: '读取组件目录',
    nameRequired: '请输入集群名称',
    nameInvalid: '名称只能包含字母和数字，中间可以用 . _ - 分隔',
    nameTooLong: (max: number) => `名称不能超过 ${max} 个字符`,
    nameDuplicate: '已有同名集群',
    portInvalid: 'API 端口必须在 1024 到 65535 之间',
    workersInvalid: (max: number) => `工作节点数必须在 0 到 ${max} 之间`,
    instanceClash: (instance: string) => `实例 ${instance} 已经存在，请换一个集群名称`,
    controlPlane: '控制面',
    worker: '工作节点',
    cpusTooFew: (label: string, min: number) => `${label}的 CPU 至少 ${min} 核`,
    memoryTooSmall: (label: string, min: number) => `${label}的内存至少 ${min} GiB`,
    diskTooSmall: (label: string) => `${label}的磁盘至少 10 GiB`,
    loadingCatalog: '正在读取组件目录…',
    templateFailed: '无法生成模板',
    generating: '正在生成模板…',
    controlPlaneEmpty: '控制面的模板不能为空',
    workerEmpty: '工作节点的模板不能为空',
    title: '新建 Kubernetes 集群',
    description: '用 kubeadm 创建一个控制面，再让工作节点加入。每个节点是一台 Lima 虚拟机。',
    nameLabel: '集群名称',
    nameHint: '节点会被命名为 名称-cp、名称-worker-1 …',
    namePlaceholder: '例如 dev、lab',
    release: 'Kubernetes 版本',
    releaseHint: '每个分支安装它最新的补丁版本',
    releaseDefault: (release: string) => `${release}（模板默认）`,
    apiPort: 'API 端口（宿主机）',
    apiPortHint: 'kubectl 通过 127.0.0.1 的这个端口访问集群',
    workers: '工作节点数',
    workersHint: '填 0 就是单节点集群，控制面同时承担工作负载',
    controlPlaneSize: '控制面规格',
    workerSize: '每个工作节点的规格',
    mirrors: '镜像加速',
    mirrorsHint: '可选。访问 registry.k8s.io、docker.io 等仓库慢或不通时使用，对控制面和工作节点都生效。',
    repository: 'Kubernetes 核心镜像仓库',
    repositoryHint: 'apiserver、etcd、coredns、pause 等，相当于 minikube 的 --image-repository',
    repositoryOfficial: '官方 registry.k8s.io',
    repositoryCustom: '自定义',
    repositoryAddress: '仓库地址',
    repositoryAddressHint: '不带 https://',
    registries: '按仓库的镜像代理（仓库=代理地址，一行一个）',
    registriesHint: '由 containerd 使用，对节点上拉取的所有镜像生效，例如 Cilium（quay.io）和 Traefik（docker.io）。仓库写 _default 表示其余所有仓库。',
    repositoryRequired: '镜像加速：请填写核心镜像仓库的地址',
    repositoryInvalid: '镜像加速：仓库地址写成 主机/路径，不带 https://',
    registryInvalid: (line: string) => `镜像加速：代理要写成"仓库=http(s)://地址"，例如 docker.io=https://mirror.example.com（${line}）`,
    registryDuplicate: (registry: string) => `镜像加速：仓库 ${registry} 重复了`,
    mirrorRepository: (repository: string) => `核心镜像仓库 ${repository}`,
    mirrorsSeparator: '；',
    mirrorsNone: '不使用',
    manifestsRequired: (label: string) => `${label}：请填写至少一个清单地址`,
    manifestInvalid: (label: string, url: string) => `${label}：清单地址必须是 https 链接，且不能含空格或引号（${url}）`,
    versionInvalid: (label: string, example: string) => `${label}：版本号的写法不对，例如 ${example}`,
    dataDir: '节点上的数据目录',
    dataDirHint: '卷存放在节点的这个目录下，用到时自动创建。留空使用默认目录。',
    hostDir: '宿主机目录（可选）',
    hostDirPlaceholder: '留空：数据放在各节点自己的磁盘里',
    hostDirLocal:
      '不填时，每个卷只存在于创建它的那个节点上：Pod 换到别的节点就读不到，也不能被多个节点同时读写（不支持 ReadWriteMany）；删除节点时数据一并删除。',
    hostDirShared:
      '所有节点都会把这个目录以可写方式挂载到数据目录，卷的数据放在本机上：任何节点都能读写（支持 ReadWriteMany），删除集群后数据仍然保留。目录不存在时会自动创建。',
    hostDirCaveat:
      '注意：挂载进来的目录不保留文件属主，chown 不生效（macOS 上被忽略，Linux 上报错）。要求数据目录归自己所有的程序（例如 PostgreSQL）不适合放在这里，请留空使用节点本地的目录。这个选项在 macOS 和 Linux 上实测过，Windows 上没有验证。',
    dataDirInvalid: (label: string) => `${label}：数据目录必须是绝对路径，只能包含字母、数字和 . _ -，并且不能是系统目录`,
    hostDirInvalid: (label: string) => `${label}：宿主机目录必须是绝对路径`,
    storageDirs: (dataDir: string, hostDir: string) =>
      hostDir ? `数据目录 ${dataDir}，挂载自本机的 ${hostDir}（所有节点共享）` : `数据目录 ${dataDir}（各节点本地）`,
    customManifests: (urls: string) => `自定义清单：${urls}`,
    component: '组件',
    version: '版本',
    manifests: '清单地址（https，一行一个，按顺序 kubectl apply）',
    templateHint: '下面是按前面的选择生成的 Lima 模板，可以直接修改，例如换镜像源、加初始化脚本、调整 kubeadm 配置。不改就按生成的内容创建。',
    edited: '（已修改）',
    controlPlaneTemplate: '控制面模板',
    workerTemplate: '工作节点模板',
    validate: '让 limactl 校验',
    restore: '恢复为生成的内容',
    workerParamsHint: '工作节点靠 url、token、discoveryTokenCaCertHash 三个参数加入集群，不要删掉。',
    summaryCluster: '集群',
    summaryDefaultRelease: '模板默认版本',
    summaryApi: 'API 地址',
    summaryNetwork: '节点网络',
    summaryNetworkValue: 'lima:user-v2（节点之间互通）',
    summaryEditedTemplate: ' · 使用修改过的模板',
    summaryEach: (size: string) => `每个 ${size}`,
    summaryTotal: '合计占用',
    summaryTotalValue: (cpus: number, memory: number, disk: number) => `${cpus} CPU · ${memory} GiB 内存 · 磁盘上限 ${disk} GiB`,
    summaryNote: '创建在后台进行：先建控制面并安装所选组件，再并行创建工作节点。首次要下载系统镜像并安装 Kubernetes，每个节点大约需要几分钟，进度会显示在集群列表里。',
    create: '创建集群',
  },

  disks: {
    description: '可以挂到实例上的独立数据盘',
    import: '导入',
    create: '新建磁盘',
    loadFailed: '读取磁盘列表失败',
    emptyTitle: '还没有磁盘',
    emptyHint: '独立磁盘不随实例删除，适合存放要长期保留的数据。创建后在实例配置的 additionalDisks 里引用它。',
    size: '容量',
    format: '格式',
    usedBy: '使用中的实例',
    location: '位置',
    unused: '未使用',
    rowActions: (name: string) => `${name} 的操作`,
    resize: '调整容量…',
    unlock: '解除占用锁',
    actions: {
      unlock: (name: string) => `解锁磁盘 ${name}`,
      delete: (name: string) => `删除磁盘 ${name}`,
      create: (name: string) => `创建磁盘 ${name}`,
      import: (name: string) => `导入磁盘 ${name}`,
      resize: (name: string) => `调整磁盘 ${name} 的容量`,
    },
    done: {
      unlocked: (name: string) => `已解锁 ${name}`,
      deleted: (name: string) => `已删除磁盘 ${name}`,
      created: (name: string) => `已创建磁盘 ${name}`,
      imported: (name: string) => `已导入磁盘 ${name}`,
      resized: (name: string) => `${name} 的容量已调整`,
    },
    deleteTitle: (name: string) => `删除磁盘 ${name}？`,
    deleteInUse: (instance: string) => `这块磁盘正被实例 ${instance} 使用，删除会强制进行。磁盘上的数据无法恢复。`,
    deleteDescription: '磁盘上的数据会一并删除，无法恢复。',
    nameRequired: '请输入磁盘名称',
    nameInvalid: '名称只能包含字母、数字和 . _ -',
    nameDuplicate: '已有同名磁盘',
    sizeInvalid: '容量写成数字加单位，例如 10GiB',
    createDescription: '创建一块空的数据盘。',
    formatQcow2: 'qcow2（按需增长）',
    fileRequired: '请选择磁盘镜像文件（绝对路径）',
    importTitle: '导入磁盘',
    importDescription: '把已有的磁盘镜像文件导入为 Lima 磁盘。',
    diskName: '磁盘名称',
    imageFile: '镜像文件',
    pickImage: '选择磁盘镜像文件',
    resizeTitle: (name: string) => `调整 ${name} 的容量`,
    resizeDescription: (size: string) => `当前 ${size}。磁盘里的文件系统需要在实例内另行扩展。`,
    newSize: '新容量',
    newSizePlaceholder: '例如 20GiB',
    resizeSubmit: '调整',
  },

  networks: {
    description: '实例可以加入的网络',
    create: '新建网络',
    loadFailed: '读取网络列表失败',
    empty: '还没有网络定义。',
    modes: {
      'user-v2': 'user-v2（用户态网络，实例之间可以互通）',
      shared: 'shared（经宿主机 NAT 上网）',
      host: 'host（只与宿主机互通）',
      bridged: 'bridged（桥接到物理网卡）',
    },
    mode: '模式',
    gateway: '网关',
    netmask: '子网掩码',
    interface: '网卡',
    deleteLabel: (name: string) => `删除网络 ${name}`,
    footnote: (code: (text: string) => ReactNode): ReactNode => (
      <>
        在新建实例的"额外网络"里写 {code('lima:网络名')} 即可加入对应网络。
        shared、host、bridged 模式在 macOS 上依赖 socket_vmnet，是否就绪见"诊断与维护"页。
      </>
    ),
    deleteTitle: (name: string) => `删除网络 ${name}？`,
    deleteDescription: '正在使用这个网络的实例下次启动时会失败，需要先改掉它们的网络配置。',
    actions: {
      delete: (name: string) => `删除网络 ${name}`,
      create: (name: string) => `创建网络 ${name}`,
    },
    done: {
      deleted: (name: string) => `已删除网络 ${name}`,
      created: (name: string) => `已创建网络 ${name}`,
    },
    nameRequired: '请输入网络名称',
    nameInvalid: '名称只能包含字母、数字和 . _ -',
    nameDuplicate: '已有同名网络',
    interfaceRequired: '桥接模式需要指定物理网卡，例如 en0',
    gatewayInvalid: '网关写成 地址/前缀长度，例如 192.168.42.1/24',
    createDescription: '定义一个网络，之后可以让多个实例加入。',
    physicalInterface: '物理网卡',
    gatewayOptional: '网关（可选）',
  },

  settings: {
    appVersion: (version: string) => `Lima Desktop ${version}`,
    loadFailed: '读取设置失败',
    saveSettings: '保存设置',
    updateBadge: '新',

    limactlTitle: 'limactl 位置',
    limactlDescription: '应用通过 limactl 管理虚拟机。默认自动查找，也可以指定一个。',
    limactlInUse: '正在使用',
    limactlVersion: '版本',
    sources: { custom: '指定的', system: '系统里安装的', managed: '应用下载的' },
    limactlAuto: '自动查找',
    limactlAutoHint: '依次在 PATH、常见的安装位置和应用自己下载的 Lima 里找。',
    limactlCustom: '指定路径',
    limactlCustomHint: '使用这个路径上的 limactl，不再自动查找。',
    limactlPath: 'limactl 的路径',
    apply: '应用',
    applyLimactl: '切换 limactl',
    limactlApplied: '已切换 limactl',

    updatesTitle: '更新',
    updatesDescription: '查看 Lima Desktop 和 Lima 有没有新版本。',
    autoCheck: '启动时自动检查更新',
    autoCheckHint: '每天最多一次，检查时会访问 github.com。',
    currentVersion: (version: string) => `当前 ${version}`,
    currentUnknown: '当前版本未知',
    latestVersion: (version: string) => `最新 ${version}`,
    updateAvailable: '有新版本',
    upToDate: '已是最新',
    openRelease: '查看发布页',
    appUpdateHint: '在发布页下载新版本，或者重新运行一键安装脚本。',
    updateDevelopment: '这是开发构建，不能在应用内升级。',
    updateNotInstalled: '应用是直接从磁盘镜像或下载目录里打开的，没有可以替换的位置。把它拖到「应用程序」文件夹后再从那里打开，就能在应用内升级。',
    updatePackage: '这份应用是通过系统的软件包安装的，替换它需要管理员权限。在终端里重新运行一键安装脚本即可升级：',
    copy: '复制',
    copyCommand: '复制命令',
    commandCopied: '已复制命令',
    installHint: '应用会下载新版本，用发布页的校验和核对后替换当前这一份；重启应用后生效。',
    installHintInstaller: '应用会下载新版本的安装程序并用发布页的校验和核对；退出应用时运行它。',
    installUpdateButton: '下载并安装',
    installUpdate: '安装新版本',
    retryUpdate: '重试',
    updateFailed: '安装新版本失败',
    downloadingUpdate: (version: string) => `正在下载 ${version}`,
    cancelUpdate: '取消',
    installingUpdate: (version: string) => `正在安装 ${version}…`,
    updateInstalled: (version: string) => `已安装 ${version}，重启应用后生效。`,
    installerReady: (version: string) => `${version} 的安装程序已下载并核对。退出应用后会运行它。`,
    restartNow: '立即重启',
    quitAndInstall: '退出并安装',
    restart: '重启应用',
    limaUpdateHint: '用安装 Lima 时的方式升级，例如 brew upgrade lima。',
    limaManagedHint: '正在使用的是应用下载的 Lima，它的版本随应用固定；升级应用后会随之更新，也可以自己安装新版本并在上面指定路径。',
    checkNow: '立即检查',
    checking: '正在检查…',
    checkUpdates: '检查更新',
    checkFailed: '上一次检查失败',
    checkedAt: (time: string) => `上次检查：${time}`,
    neverChecked: '还没有检查过',
  },

  diagnostics: {
    loadFailed: '读取诊断信息失败',
    pruneAction: '清理缓存',
    pruneTitle: '清理缓存',
    pruneDescription: '删除下载过的镜像等缓存文件，对应 limactl prune。不影响已有实例的磁盘。',
    keepReferred: '保留仍被实例或模板引用的文件',
    prune: '清理',
    sudoersTitle: '网络提权配置（sudoers）',
    sudoersDescription: 'shared、host、bridged 网络需要以 root 运行辅助程序。把下面的内容写入 /etc/sudoers.d/lima 即可授权，这一步需要你自己用管理员权限完成。',
    sudoersOK: '现有的 sudoers 文件是最新的',
    sudoersFailed: '检查没有通过',
    sudoersUnavailable: (error: string) => `无法生成 sudoers 内容：${error}`,
    copySudoers: { action: '复制 sudoers 内容', done: '已复制 sudoers 内容' },
    envTitle: '环境信息',
    envDescription: 'limactl info 的完整输出，排查问题或提交 issue 时用得上。',
    copyEnv: { action: '复制环境信息', done: '已复制环境信息' },
    confirmTitle: '清理缓存？',
    confirmKeep: '会删除不再被任何实例或模板引用的缓存文件。',
    confirmAll: '会删除全部缓存文件，下次创建实例时需要重新下载镜像。',
    pruneDone: '清理完成',
  },
}

export type Messages = typeof zh
