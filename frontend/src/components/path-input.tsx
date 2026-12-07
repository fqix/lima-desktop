import { Dialogs } from '@wailsio/runtime'
import { FolderOpenIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { useMessages } from '@/i18n'
import { notifyError } from '@/lib/feedback'

interface Props {
  id: string
  value: string
  onChange: (value: string) => void
  placeholder?: string
  // Pick a directory, not a file.
  directory?: boolean
  // Both files and directories can be picked.
  filesAndDirectories?: boolean
  dialogTitle?: string
}

// An input for a host path: it can be typed, or picked with the file dialog of the system.
export function PathInput({ id, value, onChange, placeholder, directory = false, filesAndDirectories = false, dialogTitle }: Props) {
  const m = useMessages()
  const browse = () => {
    Dialogs.OpenFile({
      Title: dialogTitle,
      CanChooseFiles: filesAndDirectories || !directory,
      CanChooseDirectories: filesAndDirectories || directory,
      CanCreateDirectories: directory,
      AllowsMultipleSelection: false,
    }).then(
      (selected) => {
        const path = Array.isArray(selected) ? selected[0] : selected
        if (path) {
          onChange(path)
        }
      },
      (err) => notifyError(m.common.openFilePicker, err),
    )
  }

  return (
    <div className="flex gap-2">
      <Input
        id={id}
        className="font-mono text-xs"
        placeholder={placeholder}
        autoComplete="off"
        spellCheck={false}
        value={value}
        onChange={(event) => onChange(event.target.value)}
      />
      <Button type="button" variant="outline" onClick={browse}>
        <FolderOpenIcon />
        {m.common.browse}
      </Button>
    </div>
  )
}
