import { useCallback, useState } from 'react'
import { Alert, App, Button, Card, Flex, Form, Input, Switch, Table, Tag, Typography } from 'antd'
import { PlayCircleOutlined } from '@ant-design/icons'
import LoadingOrError from './LoadingOrError'
import { useCurrentSchool } from '../context/SchoolContext'
import { useLoad } from '../hooks/useLoad'
import { autoCloseApi, type AutoCloseRun, type AutoCloseSettings } from '../services/settings'
import { formatDate } from '../utils/dates'
import { applyApiErrors, errorMessage } from '../utils/formErrors'

const jobs: { slot: AutoCloseRun['slot']; title: string; what: string }[] = [
  {
    slot: 'morning',
    title: 'Morning job',
    what: "Completes today's Morning Pickup trips that are still started or confirmed.",
  },
  {
    slot: 'evening',
    title: 'Evening job',
    what: "Completes all of today's trips (Morning Pickup, Evening Drop, Special) that are still started or confirmed.",
  },
]

/**
 * Settings → Auto-close: two daily jobs that complete trips a driver forgot to
 * end. Trips never confirmed by the driver (scheduled) are left alone.
 */
export default function AutoCloseSettingsCard({ schoolId }: { schoolId: string }) {
  const { message, modal } = App.useApp()
  const { school } = useCurrentSchool()
  const [form] = Form.useForm<AutoCloseSettings>()
  const load = useCallback(() => autoCloseApi.get(schoolId), [schoolId])
  const { data, setData, error, retry } = useLoad(load)
  const [saving, setSaving] = useState(false)
  const [running, setRunning] = useState<AutoCloseRun['slot'] | null>(null)
  const dateTime = new Intl.DateTimeFormat('en-GB', {
    dateStyle: 'medium',
    timeStyle: 'short',
    timeZone: school?.timezone || undefined,
  })

  async function save(v: AutoCloseSettings) {
    setSaving(true)
    try {
      setData(await autoCloseApi.update(schoolId, v))
      message.success('Auto-close settings saved.')
    } catch (e) {
      const msg = applyApiErrors(form, e)
      if (msg) message.error(msg)
    } finally {
      setSaving(false)
    }
  }

  function runNow(slot: AutoCloseRun['slot']) {
    const job = jobs.find((j) => j.slot === slot)!
    modal.confirm({
      title: `Run the ${slot} job now?`,
      content: `${job.what} Parents are not notified. The scheduled run still happens at its time.`,
      okText: 'Run now',
      onOk: async () => {
        setRunning(slot)
        try {
          const res = await autoCloseApi.runNow(schoolId, slot)
          message.success(
            res.trip_count ? `${res.trip_count} trip(s) completed.` : 'No open trips to complete.',
          )
          setData(await autoCloseApi.get(schoolId))
        } catch (e) {
          message.error(errorMessage(e))
        } finally {
          setRunning(null)
        }
      },
    })
  }

  return (
    <Card title="Auto-close trips">
      {!data ? (
        <LoadingOrError error={error} onRetry={retry} />
      ) : (
        <Flex vertical gap="large" style={{ maxWidth: 760 }}>
          <Typography.Paragraph type="secondary" style={{ margin: 0 }}>
            Drivers sometimes forget to end a trip in the app. At the times below (school time
            zone), today's trips that are still <b>started</b> or <b>confirmed</b> are marked{' '}
            <b>completed</b>. Each one gets a line in its activity ("Auto-closed by the … job") and
            in the audit log. Parents are not notified. Trips the driver never confirmed stay as
            they are.
          </Typography.Paragraph>
          <Form<AutoCloseSettings>
            form={form}
            layout="vertical"
            initialValues={data}
            onFinish={save}
          >
            {jobs.map((j) => (
              <Card key={j.slot} size="small" style={{ marginBottom: 16 }}>
                <Flex justify="space-between" align="flex-start" gap="middle" wrap>
                  <div style={{ flex: 1, minWidth: 260 }}>
                    <Typography.Text strong>{j.title}</Typography.Text>
                    <Typography.Paragraph type="secondary" style={{ margin: '4px 0 12px' }}>
                      {j.what}
                    </Typography.Paragraph>
                    <Flex gap="large" wrap align="center">
                      <Form.Item
                        name={`${j.slot}_enabled`}
                        valuePropName="checked"
                        label="On"
                        style={{ margin: 0 }}
                      >
                        <Switch />
                      </Form.Item>
                      <Form.Item
                        name={`${j.slot}_time`}
                        label="Runs at"
                        rules={[{ required: true, message: 'Choose a time' }]}
                        style={{ margin: 0 }}
                      >
                        <Input type="time" style={{ width: 140 }} />
                      </Form.Item>
                    </Flex>
                  </div>
                  <Button
                    icon={<PlayCircleOutlined />}
                    loading={running === j.slot}
                    onClick={() => runNow(j.slot)}
                  >
                    Run now
                  </Button>
                </Flex>
              </Card>
            ))}
            <Button type="primary" htmlType="submit" loading={saving}>
              Save
            </Button>
          </Form>

          <div>
            <Typography.Title level={5}>Recent runs</Typography.Title>
            {data.recent_runs.length === 0 ? (
              <Alert type="info" showIcon title="No runs yet." />
            ) : (
              <Table<AutoCloseRun>
                size="small"
                rowKey={(r) => r.ran_at + r.slot}
                pagination={false}
                dataSource={data.recent_runs}
                scroll={{ x: 560 }}
                columns={[
                  { title: 'Day', render: (_, r) => formatDate(r.run_date) },
                  {
                    title: 'Job',
                    render: (_, r) => (r.slot === 'morning' ? 'Morning' : 'Evening'),
                  },
                  {
                    title: 'Run',
                    render: (_, r) =>
                      r.manual ? (
                        <Tag>By hand{r.run_by_name ? ` · ${r.run_by_name}` : ''}</Tag>
                      ) : (
                        <Tag color="blue">Scheduled</Tag>
                      ),
                  },
                  { title: 'At', render: (_, r) => dateTime.format(new Date(r.ran_at)) },
                  { title: 'Trips completed', dataIndex: 'trip_count' },
                ]}
              />
            )}
          </div>
        </Flex>
      )}
    </Card>
  )
}
