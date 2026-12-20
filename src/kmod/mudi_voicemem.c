// SPDX-License-Identifier: GPL-2.0-only
/*
 * mudi_voicemem: lend audio-heap buffers to the modem.
 *
 * The modem's audio DSP exchanges PCM with Linux through memory both can
 * reach. On this SoC the hypervisor decides who may touch a page, so a
 * buffer has to be assigned to the modem as well as to Linux before the DSP
 * is told its address, and taken back once the DSP has let go of it. The
 * kernel exports the call for that (hyp_assign_phys) and has a reserved
 * region for audio buffers, named by the "memory-region" of the
 * qcom,msm-audio-ion-cma node; the audio driver that would normally do the
 * assignment is not part of this firmware.
 *
 * /dev/mudi-voicemem, one buffer per open file:
 *
 *   VOICEMEM_LEND     takes the fd of a dma-buf from the audio heap, checks
 *                     that it is one contiguous piece inside the reserved
 *                     region, assigns it to the modem and Linux, and returns
 *                     its physical address and size
 *   VOICEMEM_RECLAIM  assigns it back to Linux alone and drops the buffer;
 *                     the caller says so only after the DSP has unmapped it
 *
 * A file closed while its buffer is still lent (the process died, or the
 * DSP never confirmed the unmap) does not reclaim: the DSP may still write
 * there. The buffer is kept for good, off the heap, and counted in
 * /sys/module/mudi_voicemem/parameters/stranded; the module cannot be
 * unloaded any more and the router should be restarted before the next
 * call.
 */
#include <linux/dma-buf.h>
#include <linux/dma-mapping.h>
#include <linux/fs.h>
#include <linux/miscdevice.h>
#include <linux/module.h>
#include <linux/mutex.h>
#include <linux/of.h>
#include <linux/of_address.h>
#include <linux/scatterlist.h>
#include <linux/slab.h>
#include <linux/uaccess.h>

struct voicemem_lend {
	__s32 fd;	/* in: dma-buf */
	__u32 reserved; /* in: 0 */
	__u64 address;	/* out: physical address */
	__u64 size;	/* out: bytes */
};

#define VOICEMEM_LEND _IOWR('V', 1, struct voicemem_lend)
#define VOICEMEM_RECLAIM _IO('V', 2)

#define VOICEMEM_MAX (64 * 1024)

/* Hypervisor ids and rights, as the SoC's secure-buffer interface has them. */
#define VM_LINUX 3
#define VM_MODEM 15
#define RIGHT_EXEC 1
#define RIGHT_WRITE 2
#define RIGHT_READ 4

int hyp_assign_phys(phys_addr_t addr, u64 size, u32 *source_vms, int source_count,
		    int *dest_vms, int *dest_rights, int dest_count);

static struct resource region;
static unsigned int stranded;
module_param(stranded, uint, 0444);
MODULE_PARM_DESC(stranded, "buffers left with the modem by a file closed while lending");

struct voicemem {
	struct mutex lock;
	struct dma_buf *buf;
	struct dma_buf_attachment *att;
	struct sg_table *sgt;
	phys_addr_t address;
	bool lent;
};

static struct miscdevice voicemem_dev;

static void voicemem_drop(struct voicemem *v)
{
	if (v->sgt)
		dma_buf_unmap_attachment(v->att, v->sgt, DMA_BIDIRECTIONAL);
	if (v->att)
		dma_buf_detach(v->buf, v->att);
	if (v->buf)
		dma_buf_put(v->buf);
	v->sgt = NULL;
	v->att = NULL;
	v->buf = NULL;
}

static int voicemem_assign(struct voicemem *v, bool to_modem)
{
	u32 linux_only[] = { VM_LINUX }, both_src[] = { VM_MODEM, VM_LINUX };
	int both[] = { VM_MODEM, VM_LINUX }, rw[] = { RIGHT_READ | RIGHT_WRITE, RIGHT_READ | RIGHT_WRITE };
	int back[] = { VM_LINUX }, all[] = { RIGHT_READ | RIGHT_WRITE | RIGHT_EXEC };

	if (to_modem)
		return hyp_assign_phys(v->address, v->buf->size, linux_only, 1, both, rw, 2);
	return hyp_assign_phys(v->address, v->buf->size, both_src, 2, back, all, 1);
}

static bool voicemem_inside(struct voicemem *v)
{
	return v->address >= region.start && v->address + v->buf->size - 1 <= region.end;
}

static long voicemem_lend(struct voicemem *v, void __user *arg)
{
	struct voicemem_lend req;
	long ret;

	if (v->buf)
		return -EBUSY;
	if (copy_from_user(&req, arg, sizeof(req)))
		return -EFAULT;
	if (req.fd < 0 || req.reserved)
		return -EINVAL;
	v->buf = dma_buf_get(req.fd);
	if (IS_ERR(v->buf)) {
		ret = PTR_ERR(v->buf);
		v->buf = NULL;
		return ret;
	}
	ret = -EINVAL;
	if (!v->buf->size || v->buf->size > VOICEMEM_MAX || !PAGE_ALIGNED(v->buf->size))
		goto drop;
	v->att = dma_buf_attach(v->buf, voicemem_dev.this_device);
	if (IS_ERR(v->att)) {
		ret = PTR_ERR(v->att);
		v->att = NULL;
		goto drop;
	}
	v->sgt = dma_buf_map_attachment(v->att, DMA_BIDIRECTIONAL);
	if (IS_ERR(v->sgt)) {
		ret = PTR_ERR(v->sgt);
		v->sgt = NULL;
		goto drop;
	}
	/* One piece, wholly inside the region reserved for audio: nothing
	 * else may ever be handed to the modem through this device. */
	ret = -ERANGE;
	if (v->sgt->orig_nents != 1 || v->sgt->sgl->length != v->buf->size)
		goto drop;
	/* This device has no IOMMU, so its bus address is the physical one;
	 * a heap that fills in pages instead gives it through them. */
	v->address = sg_dma_address(v->sgt->sgl);
	if (!voicemem_inside(v) && sg_page(v->sgt->sgl))
		v->address = sg_phys(v->sgt->sgl);
	if (!voicemem_inside(v))
		goto drop;
	if (!try_module_get(THIS_MODULE)) {
		ret = -ENODEV;
		goto drop;
	}
	ret = voicemem_assign(v, true);
	if (ret) {
		module_put(THIS_MODULE);
		goto drop;
	}
	v->lent = true;
	req.address = v->address;
	req.size = v->buf->size;
	if (copy_to_user(arg, &req, sizeof(req))) {
		/* The caller never learns the address, so the DSP never will. */
		if (!voicemem_assign(v, false)) {
			v->lent = false;
			module_put(THIS_MODULE);
			ret = -EFAULT;
			goto drop;
		}
		return -EFAULT;
	}
	return 0;
drop:
	voicemem_drop(v);
	return ret;
}

static long voicemem_reclaim(struct voicemem *v)
{
	int ret;

	if (!v->lent)
		return -ENODATA;
	ret = voicemem_assign(v, false);
	if (ret)
		return ret;
	v->lent = false;
	module_put(THIS_MODULE);
	voicemem_drop(v);
	return 0;
}

static long voicemem_ioctl(struct file *file, unsigned int cmd, unsigned long arg)
{
	struct voicemem *v = file->private_data;
	long ret;

	mutex_lock(&v->lock);
	switch (cmd) {
	case VOICEMEM_LEND:
		ret = voicemem_lend(v, (void __user *)arg);
		break;
	case VOICEMEM_RECLAIM:
		ret = voicemem_reclaim(v);
		break;
	default:
		ret = -ENOTTY;
	}
	mutex_unlock(&v->lock);
	return ret;
}

static int voicemem_open(struct inode *inode, struct file *file)
{
	struct voicemem *v = kzalloc(sizeof(*v), GFP_KERNEL);

	if (!v)
		return -ENOMEM;
	mutex_init(&v->lock);
	file->private_data = v;
	return 0;
}

static int voicemem_release(struct inode *inode, struct file *file)
{
	struct voicemem *v = file->private_data;

	if (v->lent) {
		/* Keeps the buffer, its reference and the module reference. */
		stranded++;
		pr_err("mudi_voicemem: %zu bytes at %pa stay with the modem; restart the router\n",
		       v->buf->size, &v->address);
		return 0;
	}
	voicemem_drop(v);
	kfree(v);
	return 0;
}

static const struct file_operations voicemem_fops = {
	.owner = THIS_MODULE,
	.open = voicemem_open,
	.release = voicemem_release,
	.unlocked_ioctl = voicemem_ioctl,
	.compat_ioctl = voicemem_ioctl,
	.llseek = no_llseek,
};

static struct miscdevice voicemem_dev = {
	.minor = MISC_DYNAMIC_MINOR,
	.name = "mudi-voicemem",
	.fops = &voicemem_fops,
	.mode = 0600,
};

static int __init voicemem_init(void)
{
	struct device_node *ion, *mem;
	int ret;

	/* The board must say itself that audio buffers are assigned by the
	 * hypervisor, and where they live. */
	ion = of_find_compatible_node(NULL, NULL, "qcom,msm-audio-ion-cma");
	if (!ion)
		return -ENODEV;
	if (!of_property_read_bool(ion, "qcom,scm-mp-enabled")) {
		of_node_put(ion);
		return -ENODEV;
	}
	mem = of_parse_phandle(ion, "memory-region", 0);
	of_node_put(ion);
	if (!mem)
		return -ENODEV;
	ret = of_address_to_resource(mem, 0, &region);
	of_node_put(mem);
	if (ret)
		return ret;

	ret = misc_register(&voicemem_dev);
	if (ret)
		return ret;
	ret = dma_coerce_mask_and_coherent(voicemem_dev.this_device, DMA_BIT_MASK(32));
	if (ret) {
		misc_deregister(&voicemem_dev);
		return ret;
	}
	pr_info("mudi_voicemem: audio region %pR\n", &region);
	return 0;
}

static void __exit voicemem_exit(void)
{
	misc_deregister(&voicemem_dev);
}

module_init(voicemem_init);
module_exit(voicemem_exit);
MODULE_LICENSE("GPL v2");
MODULE_DESCRIPTION("Lend audio-heap buffers to the modem on the GL-E5800");
MODULE_IMPORT_NS(DMA_BUF);
